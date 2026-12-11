package apistub

import (
	"embed"
	"io/fs"
)

//go:embed all:fixtures
var embedded embed.FS

// Fixtures returns the fixed files: answers of the KubeRocketCI API to real runs, with fake names and addresses.
// One directory is one scenario.
func Fixtures() fs.FS {
	fsys, err := fs.Sub(embedded, "fixtures")
	if err != nil {
		panic(err)
	}

	return fsys
}
