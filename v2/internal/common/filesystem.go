package common

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
)

func getProgramDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}

	dir := filepath.Join(home, ".local", "share", "message-sentry")

	ownerOnlyAcess := 0o700
	if err := os.MkdirAll(dir, os.FileMode(ownerOnlyAcess)); err != nil {
		return "", fmt.Errorf("creating program directory: %w", err)
	}
	return dir, nil
}

func requireGetProgramDirectory() string {
	dir, err := getProgramDirectory()
	if err != nil {
		log.Fatal().Msgf("getting program directory: %s", err)
	}
	return dir
}
