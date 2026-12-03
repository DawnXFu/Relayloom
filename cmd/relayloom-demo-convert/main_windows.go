package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"relayloom/internal/infrastructure/sqlite"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 3 && args[0] == "convert" {
		paths, err := absolutePaths(args[1:])
		if err != nil {
			return err
		}
		report, err := sqlite.ConvertDemoBackup(ctx, paths[0], paths[1])
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	if len(args) == 5 && args[0] == "activate" {
		paths, err := absolutePaths(args[1:4])
		if err != nil {
			return err
		}
		if err := sqlite.ActivateDemoCandidate(ctx, paths[0], paths[1], paths[2], args[4]); err != nil {
			return err
		}
		fmt.Println("demo candidate enabled and SHA-256 verified")
		return nil
	}
	return fmt.Errorf("usage:\n  relayloom-demo-convert convert <v1-backup-dir> <new-candidate-dir>\n  relayloom-demo-convert activate <active-dir> <v1-backup-dir> <candidate-dir> <candidate-sha256>")
}

func absolutePaths(paths []string) ([]string, error) {
	for i, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		paths[i] = absolute
	}
	return paths, nil
}
