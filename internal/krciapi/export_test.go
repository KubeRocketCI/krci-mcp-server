package krciapi

import "time"

func (c *Client) TimeLimit() time.Duration {
	return c.timeLimit
}

func (c *Client) SetTimeLimit(limit time.Duration) {
	c.timeLimit = limit
}

func (c *Client) SetClock(now func() time.Time) {
	c.now = now
}
