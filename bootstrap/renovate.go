package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	enableRenovateEnv               = "BOOTSTRAP_ENABLE_RENOVATE"
	renovateInstallationIDEnv       = "BOOTSTRAP_RENOVATE_INSTALLATION_ID"
	enableRenovateTitle             = "Enable Renovate?"
	enableRenovateDescription       = "Add this repository to Renovate using gh, or open GitHub to install the app."
	renovateInstallationDescription = "Use the numeric ID from the installed Renovate app's settings URL.\n" +
		"Leave empty to open GitHub setup. Approval must be completed in the browser."
	renovateInstallationURL = "https://github.com/apps/renovate/installations/new"
)

func validateRenovateInstallationID(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	id, err := strconv.ParseUint(value, 10, 63)
	if err != nil || id <= 0 {
		return errors.New("installation ID must be a positive integer or empty")
	}
	return nil
}

func setupRenovate(cfg *config) error {
	if cfg.renovateInstallationID == "" {
		return openRenovateSetup()
	}
	if _, err := findExecutable("gh"); err != nil {
		return fmt.Errorf("GitHub CLI (gh) is required to enable Renovate: %w", err)
	}

	repoName := cfg.accountName + "/" + cfg.repoName
	var repo struct {
		ID          int64                `json:"id"`
		Permissions struct{ Admin bool } `json:"permissions"`
	}
	if err := githubAPI(&repo, "", repositoryAPIPath(repoName)); err != nil {
		return fmt.Errorf("read repository %s: %w", repoName, err)
	}
	if repo.ID <= 0 || !repo.Permissions.Admin {
		return fmt.Errorf("repository admin access is required to enable Renovate for %s", repoName)
	}
	endpoint := fmt.Sprintf("user/installations/%s/repositories/%d", cfg.renovateInstallationID, repo.ID)
	if err := githubAPI(nil, "", endpoint, "--method", "PUT"); err != nil {
		return fmt.Errorf("add %s to Renovate installation %s: %w; check the installation ID and token permissions, "+
			"or complete setup at %s", repoName, cfg.renovateInstallationID, err, renovateInstallationURL)
	}
	fmt.Printf("  Enabled Renovate for %s\n", repoName)
	return nil
}

func openRenovateSetup() error {
	fmt.Printf("  Renovate setup needs your approval in GitHub: %s\n", renovateInstallationURL)
	command := "xdg-open"
	args := []string{renovateInstallationURL}
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "windows":
		command = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", renovateInstallationURL}
	}
	cmd := exec.CommandContext(context.Background(), command, args...)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open Renovate setup at %s: %w", renovateInstallationURL, err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	// Some URL openers stay attached to the browser. Wait only for startup errors.
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf(
				"open Renovate setup at %s: %w: %s",
				renovateInstallationURL,
				err,
				strings.TrimSpace(output.String()),
			)
		}
	case <-time.After(time.Second):
	}
	fmt.Println("  Complete Renovate installation and grant access to this repository in the browser.")
	return nil
}
