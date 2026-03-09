package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

type Root struct {
	path string
}

func New(path string) (*Root, error) {
	if strings.TrimSpace(path) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		path = wd
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &Root{path: filepath.Clean(abs)}, nil
}

func (r *Root) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}
