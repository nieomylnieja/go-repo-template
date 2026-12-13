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

	enableRenovateApproveEnv         = "BOOTSTRAP_ENABLE_RENOVATE_APPROVE"
	renovateApproveInstallationIDEnv = "BOOTSTRAP_RENOVATE_APPROVE_INSTALLATION_ID"
	enableRenovateApproveTitle       = "Enable Renovate Approve?"
	enableRenovateApproveDescription = "Approve Renovate PRs with automerge enabled.\n" +
		"Requires a separate GitHub app installation."
	renovateApproveInstallationDescription = "Use the numeric ID from Renovate Approve's installed app settings URL.\n" +
		"Leave empty to open GitHub setup. Approval must be completed in the browser."
	renovateApproveInstallationURL = "https://github.com/apps/renovate-approve/installations/new"
)

func validateInstallationID(value string) error {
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

func validateRenovateApproveInstallationID(value string, cfg *config) error {
	if err := validateInstallationID(value); err != nil {
		return err
	}
	value = strings.TrimSpace(value)
	renovateID := strings.TrimSpace(cfg.renovateInstallationID)
	if cfg.enableRenovate && value != "" && renovateID != "" &&
		strings.TrimLeft(value, "0") == strings.TrimLeft(renovateID, "0") {
		return errors.New("the Renovate and Renovate Approve installation IDs must differ")
	}
	return nil
}

func setupRenovateApp(cfg *config, appName, installationID, installationURL string) error {
	if installationID == "" {
		return openRenovateAppSetup(appName, installationURL)
	}
	if _, err := findExecutable("gh"); err != nil {
		return fmt.Errorf("GitHub CLI (gh) is required to enable %s: %w", appName, err)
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
		return fmt.Errorf("repository admin access is required to enable %s for %s", appName, repoName)
	}
	endpoint := fmt.Sprintf("user/installations/%s/repositories/%d", installationID, repo.ID)
	if err := githubAPI(nil, "", endpoint, "--method", "PUT"); err != nil {
		return fmt.Errorf("add %s to %s installation %s: %w; check the installation ID and token permissions, "+
			"or complete setup at %s", repoName, appName, installationID, err, installationURL)
	}
	fmt.Printf("  Enabled %s for %s\n", appName, repoName)
	return nil
}

func openRenovateAppSetup(appName, installationURL string) error {
	fmt.Printf("  %s setup needs your approval in GitHub: %s\n", appName, installationURL)
	command := "xdg-open"
	args := []string{installationURL}
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "windows":
		command = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", installationURL}
	}
	//nolint:gosec // G204: callers supply fixed app URLs and platform-specific opener arguments.
	cmd := exec.CommandContext(context.Background(), command, args...)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s setup at %s: %w", appName, installationURL, err)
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
				"open %s setup at %s: %w: %s",
				appName,
				installationURL,
				err,
				strings.TrimSpace(output.String()),
			)
		}
	case <-time.After(time.Second):
	}
	fmt.Printf("  Complete %s installation and grant access to this repository in the browser.\n", appName)
	return nil
}
