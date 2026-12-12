package krciapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

//go:embed openapi/spec.json
var contractDocument []byte

var contractVersion, contractMajor = ownContract()

func ContractVersion() string {
	return contractVersion
}

func ownContract() (version string, major int) {
	var document struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.Unmarshal(contractDocument, &document); err != nil {
		panic(fmt.Sprintf("the contract copy: %v", err))
	}

	major, ok := majorVersion(document.Info.Version)
	if !ok {
		panic(fmt.Sprintf("the contract copy: info.version %q is not major.minor.patch", document.Info.Version))
	}

	return document.Info.Version, major
}

// majorVersion takes the version grammar of the krci CLI.
func majorVersion(version string) (int, bool) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, false
	}

	numbers := make([]int, len(parts))

	for i, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" || (len(part) > 1 && part[0] == '0') {
			return 0, false
		}

		number, err := strconv.Atoi(part)
		if err != nil {
			return 0, false
		}

		numbers[i] = number
	}

	return numbers[0], true
}
