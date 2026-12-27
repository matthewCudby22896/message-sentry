// Package common provides helpers shared across the project.
package common

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
)

var (
	once       sync.Once
	programDir = ""
)

func createProgramDirectory() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("finding home directory: %w", err)
	}
	dir := filepath.Join(home, ".local", "share", "message-sentry")

	ownerOnlyAcess := 0o700
	if err := os.MkdirAll(dir, os.FileMode(ownerOnlyAcess)); err != nil {
		return fmt.Errorf("creating program directory: %w", err)
	}
	programDir = dir
	return nil
}

func ProgramDirectory() string {
	once.Do(func() {
		err := createProgramDirectory()
		if err != nil {
			log.Fatalf("setting program directory: %s", err)
		}
	})
	return programDir
}
