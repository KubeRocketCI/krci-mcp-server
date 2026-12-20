package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi"
	"github.com/KubeRocketCI/krci-mcp-server/internal/krciapi/restapi"
)

type clock interface {
	Now() time.Time
	// Sleep returns the error of ctx when ctx ends first.
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type timing struct {
	Clock    clock
	Poll     time.Duration
	Progress time.Duration
}

var defaultTiming = timing{Clock: realClock{}, Poll: 10 * time.Second, Progress: 30 * time.Second}

type toolEnv struct {
	client *krciapi.Client
	timing timing
}

func (env toolEnv) waitForEnd(
	ctx context.Context, req *mcp.CallToolRequest, request krciapi.Request, wait time.Duration,
) (json.RawMessage, error) {
	clock := env.timing.Clock
	start := clock.Now()
	deadline := start.Add(wait)
	nextProgress := start.Add(env.timing.Progress)

	var (
		last   json.RawMessage
		status restapi.PipelineRunBasicStatus
	)

	for {
		answer, err := env.client.Call(ctx, request)

		switch callErr, ok := errors.AsType[*krciapi.Error](err); {
		case err == nil:
			status = runStatus(answer)
			if !inProgress(status) {
				return answer, nil
			}

			last = answer
		case !ok || !callErr.Transient():
			return nil, err
		}

		now := clock.Now()

		left := deadline.Sub(now)
		if left <= 0 {
			if last == nil {
				return nil, err
			}

			return last, nil
		}

		if !now.Before(nextProgress) {
			notifyProgress(ctx, req, now.Sub(start), wait, status)

			nextProgress = nextProgress.Add(env.timing.Progress)
		}

		if err := clock.Sleep(ctx, min(env.timing.Poll, left)); err != nil {
			return nil, err
		}
	}
}

func notifyProgress(
	ctx context.Context, req *mcp.CallToolRequest, waited, wait time.Duration, status restapi.PipelineRunBasicStatus,
) {
	if req == nil || req.Session == nil || req.Params == nil {
		return
	}

	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}

	params := &mcp.ProgressNotificationParams{
		ProgressToken: token,
		Progress:      waited.Seconds(),
		Total:         wait.Seconds(),
	}

	if status != "" {
		params.Message = fmt.Sprintf("The PipelineRun is %s.", status)
	}

	// A failed notification does not end the wait.
	_ = req.Session.NotifyProgress(ctx, params)
}

func runStatus(answer json.RawMessage) restapi.PipelineRunBasicStatus {
	var run struct {
		Status restapi.PipelineRunBasicStatus `json:"status"`
	}

	_ = json.Unmarshal(answer, &run)

	return run.Status
}

func inProgress(status restapi.PipelineRunBasicStatus) bool {
	switch status {
	case restapi.PipelineRunBasicStatusPending, restapi.PipelineRunBasicStatusRunning,
		restapi.PipelineRunBasicStatusCancelling:
		return true
	default:
		return false
	}
}
