package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/chavisnguyen/webplug/internal/api"
)

// `webplug export [file]` and `webplug import <file>` talk to a running webplug (it holds the browsers).

const defaultSessionFile = "webplug-sessions.json"

func cliRequest(method, path string, body []byte) ([]byte, error) {
	home, _ := os.UserHomeDir()
	dir := env("WEBPLUG_HOME", filepath.Join(home, ".webplug"))
	req, err := http.NewRequest(method, "http://"+env("WEBPLUG_ADDR", "127.0.0.1:3030")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+loadToken(dir))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("webplug is not running (start it with `make run`): %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("webplug answered %s: %s", resp.Status, bytes.TrimSpace(data))
	}
	return data, nil
}

func cliExport(args []string) {
	file := defaultSessionFile
	if len(args) > 0 {
		file = args[0]
	}
	data, err := cliRequest("GET", "/v1/export", nil)
	die(err)
	var sf api.SessionFile
	die(json.Unmarshal(data, &sf))
	if file == "-" {
		os.Stdout.Write(data)
	} else {
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		die(err)
		f.Chmod(0o600) // also when the file already existed with wider permissions
		_, err = f.Write(data)
		die(err)
		die(f.Close())
	}
	fmt.Fprintf(os.Stderr, "exported %d logged-in account(s) to %s\n", len(sf.Accounts), file)
	for _, s := range sf.Skipped {
		fmt.Fprintf(os.Stderr, "  skipped %s: %s\n", s.Name, s.Reason)
	}
	fmt.Fprintln(os.Stderr, "This file is your logged-in session: anyone who has it can act as you. Keep it private.")
}

func cliImport(args []string) {
	if len(args) < 1 {
		die(fmt.Errorf("usage: webplug import <file>"))
	}
	body, err := os.ReadFile(args[0])
	die(err)
	data, err := cliRequest("POST", "/v1/import", body)
	die(err)
	var results []api.ImportResult
	die(json.Unmarshal(data, &results))
	failed := 0
	for _, r := range results {
		if r.OK {
			fmt.Printf("  %-20s logged in\n", r.Name)
		} else {
			failed++
			fmt.Printf("  %-20s FAILED: %s\n", r.Name, r.Error)
		}
	}
	fmt.Printf("imported %d of %d account(s)\n", len(results)-failed, len(results))
	if failed > 0 {
		os.Exit(1)
	}
}
