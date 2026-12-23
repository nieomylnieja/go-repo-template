// Package main provides an interactive CLI for bootstrapping new Go projects from this template.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/huh"
)

const (
	templateCmdDir = "cmd/x-repo-name"

	goreleaserSecretName     = "GORELEASER_TOKEN"
	releaseDrafterSecretName = "RELEASE_DRAFTER_TOKEN"

	releaseRepositoryScope     = "Create a fine-grained personal access token for this repository.\n"
	goreleaserTokenDescription = releaseRepositoryScope +
		"Contents: Read and write. Metadata: Read-only (automatic).\n" +
		"Paste the token to set " + goreleaserSecretName + ". Input is hidden."
	releaseDrafterTokenDescription = releaseRepositoryScope +
		"Contents: Read and write. Pull requests: Read-only.\n" +
		"Metadata: Read-only (automatic).\n" +
		"Paste the token to set " + releaseDrafterSecretName + ". Input is hidden."
	resetHistoryTitle       = "Reset Git History and Push?"
	resetHistoryDescription = "Replace the history of the current branch locally and on origin with one bootstrap commit."

	copyProtectionsTitle       = "Copy GitHub Repository Protections?"
	copyProtectionsDescription = "Copy rulesets and classic branch protection from the GitHub template using gh."
	copySettingsTitle          = "Copy GitHub Repository Settings?"
	copySettingsDescription    = "Copy merge defaults, repository features, labels, topics, and Actions policies using gh."

	copyProtectionsEnv = "BOOTSTRAP_COPY_PROTECTIONS"
	copySettingsEnv    = "BOOTSTRAP_COPY_SETTINGS"
)

var (
	findExecutable   = exec.LookPath
	runGitCommand    = runExternalCommand
	runGitHubCommand = runExternalCommand
)

type config struct {
	accountName                   string
	repoName                      string
	includeBinary                 bool
	includeVersion                bool
	setupSecrets                  bool
	goreleaserToken               string
	releaseDrafterToken           string
	resetHistory                  bool
	copyProtections               bool
	copySettings                  bool
	copyOnly                      bool
	enableRenovate                bool
	renovateInstallationID        string
	enableRenovateApprove         bool
	renovateApproveInstallationID string
}

type configPage struct {
	fields []huh.Field
	hidden func() bool
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Stdin, os.Stdout)
	if err != nil {
		return err
	}

	if cfg.copyOnly {
		settings, err := prepareTemplateCopy(cfg)
		if err != nil {
			return err
		}
		return settings.apply()
	}

	fmt.Println("\n🚀 Bootstrapping project with the following configuration:")
	fmt.Printf("  Account: %s\n", cfg.accountName)
	fmt.Printf("  Repository: %s\n", cfg.repoName)
	fmt.Printf("  Binary support: %v\n", cfg.includeBinary)
	fmt.Printf("  Versioning support: %v\n", cfg.includeVersion)
	fmt.Printf("  Secret setup: %v\n", cfg.setupSecrets)
	fmt.Printf("  Copy GitHub repository protections: %v\n", cfg.copyProtections)
	fmt.Printf("  Copy GitHub repository settings: %v\n", cfg.copySettings)
	fmt.Printf("  Enable Renovate: %v\n", cfg.enableRenovate)
	fmt.Printf("  Enable Renovate Approve: %v\n", cfg.enableRenovateApprove)
	fmt.Printf("  Reset Git history and push: %v\n\n", cfg.resetHistory)

	if err := bootstrap(cfg); err != nil {
		return fmt.Errorf("bootstrap failed: %w", err)
	}

	fmt.Println("✅ Bootstrap complete!")
	return nil
}

func loadConfig(in io.Reader, out io.Writer) (*config, error) {
	if accountName := os.Getenv("BOOTSTRAP_ACCOUNT"); accountName != "" {
		return loadConfigFromEnv(accountName)
	}
	for _, key := range []string{copyProtectionsEnv, copySettingsEnv} {
		if os.Getenv(key) != "" {
			return nil, fmt.Errorf("set BOOTSTRAP_ACCOUNT and BOOTSTRAP_REPO with %s", key)
		}
	}
	f, err := os.Open("/dev/tty")
	if err != nil {
		return nil, fmt.Errorf("interactive mode requires a TTY; set BOOTSTRAP_ACCOUNT and BOOTSTRAP_REPO: %w", err)
	}
	_ = f.Close() // probe only, never written to; close error is not actionable
	return loadConfigInteractive(in, out)
}

func loadConfigFromEnv(accountName string) (*config, error) {
	repoName := os.Getenv("BOOTSTRAP_REPO")
	if repoName == "" {
		return nil, errors.New("BOOTSTRAP_REPO environment variable is required when BOOTSTRAP_ACCOUNT is set")
	}
	accountName = strings.TrimSpace(accountName)
	repoName = strings.TrimSpace(repoName)
	if err := validateName(accountName, "BOOTSTRAP_ACCOUNT"); err != nil {
		return nil, err
	}
	if err := validateName(repoName, "BOOTSTRAP_REPO"); err != nil {
		return nil, err
	}
	protections, err := loadCopyMode(copyProtectionsEnv)
	if err != nil {
		return nil, err
	}
	settings, err := loadCopyMode(copySettingsEnv)
	if err != nil {
		return nil, err
	}
	cfg := &config{
		accountName:     accountName,
		repoName:        repoName,
		copyProtections: protections == "true" || protections == "only",
		copySettings:    settings == "true" || settings == "only",
		copyOnly:        protections == "only" || settings == "only",
	}
	if cfg.copyOnly {
		return cfg, nil
	}
	includeBinary := os.Getenv("BOOTSTRAP_NO_BINARY") != "true"
	includeVersion := os.Getenv("BOOTSTRAP_NO_VERSIONING") != "true"
	setupSecrets := os.Getenv("BOOTSTRAP_SETUP_SECRETS") == "true" && (includeBinary || includeVersion)
	var goreleaserToken string
	var releaseDrafterToken string
	if setupSecrets && includeBinary {
		goreleaserToken = strings.TrimSpace(os.Getenv("BOOTSTRAP_GORELEASER_TOKEN"))
		if goreleaserToken == "" {
			return nil, errors.New(
				"BOOTSTRAP_GORELEASER_TOKEN environment variable is required " +
					"when BOOTSTRAP_SETUP_SECRETS=true and binary support is enabled",
			)
		}
	}
	if setupSecrets && includeVersion {
		releaseDrafterToken = strings.TrimSpace(os.Getenv("BOOTSTRAP_RELEASE_DRAFTER_TOKEN"))
		if releaseDrafterToken == "" {
			return nil, errors.New(
				"BOOTSTRAP_RELEASE_DRAFTER_TOKEN environment variable is required " +
					"when BOOTSTRAP_SETUP_SECRETS=true and versioning support is enabled",
			)
		}
	}
	cfg.includeBinary = includeBinary
	cfg.includeVersion = includeVersion
	cfg.setupSecrets = setupSecrets
	cfg.goreleaserToken = goreleaserToken
	cfg.releaseDrafterToken = releaseDrafterToken
	cfg.enableRenovate = os.Getenv(enableRenovateEnv) == "true"
	if cfg.enableRenovate {
		cfg.renovateInstallationID = strings.TrimSpace(os.Getenv(renovateInstallationIDEnv))
		if err := validateInstallationID(cfg.renovateInstallationID); err != nil {
			return nil, fmt.Errorf("%s: %w", renovateInstallationIDEnv, err)
		}
	}
	cfg.enableRenovateApprove = os.Getenv(enableRenovateApproveEnv) == "true"
	if cfg.enableRenovateApprove {
		cfg.renovateApproveInstallationID = strings.TrimSpace(os.Getenv(renovateApproveInstallationIDEnv))
		if err := validateRenovateApproveInstallationID(cfg.renovateApproveInstallationID, cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", renovateApproveInstallationIDEnv, err)
		}
	}
	return cfg, nil
}

func loadCopyMode(key string) (string, error) {
	switch mode := os.Getenv(key); mode {
	case "", "false", "true", "only":
		return mode, nil
	default:
		return "", fmt.Errorf("%s must be true, false, or only", key)
	}
}

func loadConfigInteractive(in io.Reader, out io.Writer) (*config, error) {
	cfg := &config{}
	if accountName, repoName := detectRepositoryIdentity(); accountName != "" && repoName != "" {
		cfg.accountName = accountName
		cfg.repoName = repoName
	}
	accessible := os.Getenv("ACCESSIBLE") != ""
	goReleaserTitle, goReleaserDescription := promptText("GoReleaser Token", goreleaserTokenDescription, accessible)
	drafterTitle, drafterDescription := promptText("Release Drafter Token", releaseDrafterTokenDescription, accessible)
	resetTitle, resetDescription := promptText(resetHistoryTitle, resetHistoryDescription, accessible)
	protectionsTitle, protectionsDescription := promptText(copyProtectionsTitle, copyProtectionsDescription, accessible)
	settingsTitle, settingsDescription := promptText(copySettingsTitle, copySettingsDescription, accessible)
	renovateTitle, renovateDescription := promptText(enableRenovateTitle, enableRenovateDescription, accessible)
	installationTitle, installationDescription := promptText(
		"Renovate Installation ID (optional)", renovateInstallationDescription, accessible,
	)
	approveTitle, approveDescription := promptText(
		enableRenovateApproveTitle,
		enableRenovateApproveDescription,
		accessible,
	)
	approveInstallationTitle, approveInstallationDescription := promptText(
		"Renovate Approve Installation ID (optional)", renovateApproveInstallationDescription, accessible,
	)

	accountInput := huh.NewInput().
		Title("GitHub Account Name").
		Description("The GitHub account or organization that owns this repository").
		Value(&cfg.accountName).
		Validate(func(s string) error {
			return validateName(strings.TrimSpace(s), "account name")
		})
	repoInput := huh.NewInput().
		Title("Repository Name").
		Description("The name of your new repository").
		Value(&cfg.repoName).
		Validate(func(s string) error {
			return validateName(strings.TrimSpace(s), "repository name")
		})
	binaryConfirm := huh.NewConfirm().
		Title("Include Binary Support?").
		Description("Include goreleaser configuration and binary build workflows").
		Value(&cfg.includeBinary)
	versionConfirm := huh.NewConfirm().
		Title("Include Versioning Support?").
		Description("Include release drafter and automated versioning workflows").
		Value(&cfg.includeVersion)
	setupSecretsConfirm := huh.NewConfirm().
		Title("Set GitHub Release Secrets?").
		DescriptionFunc(func() string {
			return releaseSecretsDescription(cfg)
		}, []any{&cfg.includeBinary, &cfg.includeVersion}).
		Value(&cfg.setupSecrets)
	goreleaserTokenInput := huh.NewInput().
		Title(goReleaserTitle).
		Description(goReleaserDescription).
		EchoMode(huh.EchoModePassword).
		Value(&cfg.goreleaserToken).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("GoReleaser token cannot be empty")
			}
			return nil
		})
	releaseDrafterTokenInput := huh.NewInput().
		Title(drafterTitle).
		Description(drafterDescription).
		EchoMode(huh.EchoModePassword).
		Value(&cfg.releaseDrafterToken).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				//nolint:staticcheck // ST1005: Release Drafter is a product name in a user-facing message.
				return errors.New("Release Drafter token cannot be empty")
			}
			return nil
		})
	resetHistoryConfirm := huh.NewConfirm().
		Title(resetTitle).
		Description(resetDescription).
		Value(&cfg.resetHistory)
	copyProtectionsConfirm := huh.NewConfirm().
		Title(protectionsTitle).
		Description(protectionsDescription).
		Value(&cfg.copyProtections)
	copySettingsConfirm := huh.NewConfirm().
		Title(settingsTitle).
		Description(settingsDescription).
		Value(&cfg.copySettings)
	renovateConfirm := huh.NewConfirm().
		Title(renovateTitle).
		Description(renovateDescription).
		Value(&cfg.enableRenovate)
	installationInput := huh.NewInput().
		Title(installationTitle).
		Description(installationDescription).
		Value(&cfg.renovateInstallationID).
		Validate(validateInstallationID)
	approveConfirm := huh.NewConfirm().
		Title(approveTitle).
		Description(approveDescription).
		Value(&cfg.enableRenovateApprove)
	approveInstallationInput := huh.NewInput().
		Title(approveInstallationTitle).
		Description(approveInstallationDescription).
		Value(&cfg.renovateApproveInstallationID).
		Validate(func(value string) error {
			return validateRenovateApproveInstallationID(value, cfg)
		})

	pages := []configPage{
		{fields: []huh.Field{accountInput, repoInput}},
		{fields: []huh.Field{binaryConfirm}},
		{fields: []huh.Field{versionConfirm}},
		{fields: []huh.Field{setupSecretsConfirm}, hidden: func() bool {
			return !cfg.includeBinary && !cfg.includeVersion
		}},
		{fields: []huh.Field{goreleaserTokenInput}, hidden: func() bool {
			return !cfg.setupSecrets || !cfg.includeBinary
		}},
		{fields: []huh.Field{releaseDrafterTokenInput}, hidden: func() bool {
			return !cfg.setupSecrets || !cfg.includeVersion
		}},
		{fields: []huh.Field{resetHistoryConfirm}},
		{fields: []huh.Field{copyProtectionsConfirm}},
		{fields: []huh.Field{copySettingsConfirm}},
		{fields: []huh.Field{renovateConfirm}},
		{fields: []huh.Field{installationInput}, hidden: func() bool {
			return !cfg.enableRenovate
		}},
		{fields: []huh.Field{approveConfirm}},
		{fields: []huh.Field{approveInstallationInput}, hidden: func() bool {
			return !cfg.enableRenovateApprove
		}},
	}
	if err := runConfigForm(in, out, pages, accessible); err != nil {
		return nil, fmt.Errorf("form error: %w", err)
	}
	cfg.accountName = strings.TrimSpace(cfg.accountName)
	cfg.repoName = strings.TrimSpace(cfg.repoName)
	cfg.renovateInstallationID = strings.TrimSpace(cfg.renovateInstallationID)
	cfg.renovateApproveInstallationID = strings.TrimSpace(cfg.renovateApproveInstallationID)
	if cfg.setupSecrets && cfg.includeBinary {
		cfg.goreleaserToken = strings.TrimSpace(cfg.goreleaserToken)
	}
	if cfg.setupSecrets && cfg.includeVersion {
		cfg.releaseDrafterToken = strings.TrimSpace(cfg.releaseDrafterToken)
	}

	return cfg, nil
}

func runConfigForm(in io.Reader, out io.Writer, pages []configPage, accessible bool) error {
	groups := make([]*huh.Group, 0, len(pages))
	for _, page := range pages {
		if !accessible {
			groups = append(groups, huh.NewGroup(page.fields...).WithHideFunc(page.hidden))
			continue
		}
		// Huh's accessible form ignores group visibility and field errors.
		if page.hidden != nil && page.hidden() {
			continue
		}
		for _, field := range page.fields {
			if err := field.RunAccessible(out, in); err != nil {
				return err
			}
			if _, err := fmt.Fprintln(out); err != nil {
				return fmt.Errorf("write form output: %w", err)
			}
		}
	}
	if accessible {
		return nil
	}
	return huh.NewForm(groups...).WithInput(in).WithOutput(out).Run()
}

func promptText(title, description string, accessible bool) (displayTitle, displayDescription string) {
	// Huh's accessible inputs and confirmations render only the title.
	if accessible {
		return description + "\n" + title, ""
	}
	return title, description
}

func releaseSecretsDescription(cfg *config) string {
	switch {
	case cfg.includeBinary && cfg.includeVersion:
		return "Creates GitHub Actions secrets " + goreleaserSecretName + " and " + releaseDrafterSecretName
	case cfg.includeBinary:
		return "Creates GitHub Actions secret " + goreleaserSecretName
	case cfg.includeVersion:
		return "Creates GitHub Actions secret " + releaseDrafterSecretName
	default:
		return "No GitHub Actions release secrets will be created"
	}
}

func detectRepositoryIdentity() (accountName, repoName string) {
	if output, err := runGitCommand("", "git", "remote", "get-url", "origin"); err == nil {
		accountName, repoName := parseGitHubRepository(strings.TrimSpace(string(output)))
		if accountName != "" && repoName != "" {
			return accountName, repoName
		}
	}

	output, err := runGitHubCommand(
		"",
		"gh",
		"repo",
		"view",
		"--json",
		"owner,name",
		"--jq",
		".owner.login + \"/\" + .name",
	)
	if err == nil {
		accountName, repoName := splitRepositoryName(strings.TrimSpace(string(output)))
		if accountName != "" && repoName != "" {
			return accountName, repoName
		}
	}

	return "", ""
}

func parseGitHubRepository(remoteURL string) (accountName, repoName string) {
	remoteURL = strings.TrimSpace(remoteURL)
	remoteURL = strings.TrimSuffix(remoteURL, ".git")

	switch {
	case strings.HasPrefix(remoteURL, "git@github.com:"):
		return splitRepositoryName(strings.TrimPrefix(remoteURL, "git@github.com:"))
	case strings.HasPrefix(remoteURL, "https://github.com/"):
		return splitRepositoryName(strings.TrimPrefix(remoteURL, "https://github.com/"))
	case strings.HasPrefix(remoteURL, "http://github.com/"):
		return splitRepositoryName(strings.TrimPrefix(remoteURL, "http://github.com/"))
	case strings.HasPrefix(remoteURL, "ssh://git@github.com/"):
		return splitRepositoryName(strings.TrimPrefix(remoteURL, "ssh://git@github.com/"))
	case strings.HasPrefix(remoteURL, "github.com/"):
		return splitRepositoryName(strings.TrimPrefix(remoteURL, "github.com/"))
	default:
		return "", ""
	}
}

func splitRepositoryName(repository string) (accountName, repoName string) {
	parts := strings.Split(strings.Trim(repository, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", ""
	}
	return parts[0], parts[1]
}

func validateName(name, field string) error {
	if name == "" {
		return fmt.Errorf("%s cannot be empty", field)
	}
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return fmt.Errorf("%s contains invalid characters", field)
	}
	return nil
}

func bootstrap(cfg *config) error {
	// The bootstrap tool runs from bootstrap/; chdir to the project root.
	if err := os.Chdir(".."); err != nil {
		return fmt.Errorf("failed to change to parent directory: %w", err)
	}

	if _, err := os.Stat("go.mod"); err != nil {
		cwd, cwdErr := os.Getwd()
		if cwdErr != nil {
			cwd = fmt.Sprintf("<unknown: %v>", cwdErr)
		}
		return fmt.Errorf("expected go.mod in %s: %w (are you running from the bootstrap directory?)", cwd, err)
	}
	if _, err := os.Stat(".git"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "  Warning: .git directory not found, this might not be a git repository\n")
		} else {
			fmt.Fprintf(os.Stderr, "  Warning: could not check for .git directory: %v\n", err)
		}
	}

	var reset *historyReset
	if cfg.resetHistory {
		var err error
		reset, err = prepareHistoryReset(cfg.accountName, cfg.repoName)
		if err != nil {
			return fmt.Errorf("cannot reset Git history: %w", err)
		}
	}
	var settings templateCopy
	if cfg.copyProtections || cfg.copySettings {
		var err error
		settings, err = prepareTemplateCopy(cfg)
		if err != nil {
			return err
		}
	}
	if cfg.setupSecrets {
		if err := setupReleaseSecrets(cfg); err != nil {
			return fmt.Errorf("failed to set up release secrets: %w", err)
		}
	}
	if cfg.enableRenovate {
		if err := setupRenovateApp(cfg, "Renovate", cfg.renovateInstallationID, renovateInstallationURL); err != nil {
			return fmt.Errorf("failed to set up Renovate: %w", err)
		}
	}
	if cfg.enableRenovateApprove {
		err := setupRenovateApp(
			cfg,
			"Renovate Approve",
			cfg.renovateApproveInstallationID,
			renovateApproveInstallationURL,
		)
		if err != nil {
			return fmt.Errorf("failed to set up Renovate Approve: %w", err)
		}
	}
	if reset == nil {
		if err := settings.apply(); err != nil {
			return err
		}
		return configureProject(cfg, false)
	}
	if err := configureProject(cfg, true); err != nil {
		return err
	}
	if err := reset.push(); err != nil {
		return err
	}
	// New protections can block the bootstrap push, so apply them after it succeeds.
	if err := settings.apply(); err != nil {
		return fmt.Errorf("history reset succeeded, but the GitHub settings copy is incomplete: %w", err)
	}
	return nil
}

func configureProject(cfg *config, stage bool) error {
	if !cfg.includeBinary {
		if err := removeBinarySupport(); err != nil {
			return fmt.Errorf("failed to remove binary support: %w", err)
		}
	} else {
		if err := renameCmd(cfg.repoName, stage); err != nil {
			return fmt.Errorf("failed to rename cmd directory: %w", err)
		}
	}

	if !cfg.includeVersion {
		if err := removeVersioningSupport(); err != nil {
			return fmt.Errorf("failed to remove versioning support: %w", err)
		}
	}

	if err := replacePlaceholders(cfg.accountName, cfg.repoName); err != nil {
		return fmt.Errorf("failed to replace placeholders: %w", err)
	}

	if err := cleanupBootstrapFiles(cfg.repoName); err != nil {
		return fmt.Errorf("failed to cleanup: %w", err)
	}

	return nil
}

func setupReleaseSecrets(cfg *config) error {
	if !cfg.includeBinary && !cfg.includeVersion {
		return nil
	}

	repo := cfg.accountName + "/" + cfg.repoName
	if _, err := findExecutable("gh"); err != nil {
		return fmt.Errorf("GitHub CLI (gh) is required to set release secrets: %w", err)
	}
	if output, err := runGitHubCommand("", "gh", "auth", "status"); err != nil {
		detail := strings.TrimSpace(string(output))
		if detail != "" {
			return fmt.Errorf("gh auth status failed: %w: %s", err, detail)
		}
		return fmt.Errorf("gh auth status failed: %w", err)
	}

	if cfg.includeBinary {
		if err := setGitHubSecret(repo, goreleaserSecretName, cfg.goreleaserToken); err != nil {
			return err
		}
	}
	if cfg.includeVersion {
		if err := setGitHubSecret(repo, releaseDrafterSecretName, cfg.releaseDrafterToken); err != nil {
			return err
		}
	}
	return nil
}

func setGitHubSecret(repo, secretName, token string) error {
	if _, err := runGitHubCommand(token, "gh", "secret", "set", secretName, "--repo", repo); err != nil {
		return fmt.Errorf("gh secret set failed for %s in %s: %w", secretName, repo, err)
	}
	fmt.Printf("  Set %s for %s\n", secretName, repo)
	return nil
}

func runExternalCommand(stdin, name string, args ...string) ([]byte, error) {
	// The bootstrap entrypoint does not expose a caller context.
	//nolint:gosec // G204: callers supply executable names and arguments as separate values.
	cmd := exec.CommandContext(context.Background(), name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return append(output, stderr.Bytes()...), err
	}
	return output, nil
}

func removeBinarySupport() error {
	fmt.Println("  Removing binary support files...")

	root, err := os.OpenRoot(".")
	if err != nil {
		return fmt.Errorf("open project root: %w", err)
	}
	defer func() {
		// The directory handle has no pending writes.
		_ = root.Close()
	}()

	filesToRemove := []string{
		templateCmdDir + "/main.go",
		".goreleaser.yml",
		".github/workflows/release.yml",
	}

	for _, file := range filesToRemove {
		if err := root.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to remove %s: %w", file, err)
		}
	}

	for _, dir := range []string{templateCmdDir, "cmd"} {
		entries, err := fs.ReadDir(root.FS(), dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", dir, err)
		}
		if len(entries) != 0 {
			break
		}
		if err := root.Remove(dir); err != nil {
			return fmt.Errorf("failed to remove %s: %w", dir, err)
		}
	}

	return removeJustfileBinaryRecipes()
}

func removeJustfileBinaryRecipes() error {
	return removeJustfileRecipes(func(line string) bool {
		return (strings.HasPrefix(line, "# Build ") && strings.HasSuffix(line, " binary")) ||
			line == "# Install x-repo-name binary" ||
			strings.HasPrefix(line, "# Build and release")
	})
}

// removeJustfileRecipes removes recipe sections from the justfile whose comment header
// matches isSectionHeader. Each section is: comment line, recipe name line, indented
// body lines, and a trailing empty line.
//
// WARNING: Section detection is tightly coupled to the justfile comment format.
// If justfile section comments change, update the callers accordingly.
func removeJustfileRecipes(isSectionHeader func(string) bool) error {
	justfilePath := "justfile"

	info, err := os.Stat(justfilePath)
	if err != nil {
		return fmt.Errorf("failed to stat justfile: %w", err)
	}

	content, err := os.ReadFile(justfilePath)
	if err != nil {
		return fmt.Errorf("failed to read justfile: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	var newLines []string
	inSection := false
	skipNextEmpty := false

	for _, line := range lines {
		if !inSection && isSectionHeader(line) {
			inSection = true
			skipNextEmpty = false
			continue
		}

		if inSection && len(line) > 0 && line[0] != ' ' && line[0] != '\t' && line[0] != '#' {
			skipNextEmpty = true
			continue
		}

		if inSection && len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			continue
		}

		if inSection && len(strings.TrimSpace(line)) == 0 {
			inSection = false
			if skipNextEmpty {
				skipNextEmpty = false
				continue
			}
		}

		newLines = append(newLines, line)
	}

	if inSection {
		return errors.New("justfile section was never closed (no trailing blank line)")
	}

	newContent := strings.Join(newLines, "\n")
	//nolint:gosec // G306: preserving original file permissions is intentional
	if err := os.WriteFile(justfilePath, []byte(newContent), info.Mode().Perm()); err != nil {
		return fmt.Errorf("failed to write justfile: %w", err)
	}

	return nil
}

func removeJustfileRecipeDependency(recipeName, dependencyName string) error {
	justfilePath := "justfile"

	info, err := os.Stat(justfilePath)
	if err != nil {
		return fmt.Errorf("failed to stat justfile: %w", err)
	}

	content, err := os.ReadFile(justfilePath)
	if err != nil {
		return fmt.Errorf("failed to read justfile: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	recipePrefix := recipeName + ":"
	changed := false

	for i, line := range lines {
		if !strings.HasPrefix(line, recipePrefix) {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != recipePrefix {
			continue
		}

		dependencies := fields[1:]
		filteredDependencies := dependencies[:0]
		for _, dependency := range dependencies {
			if dependency != dependencyName {
				filteredDependencies = append(filteredDependencies, dependency)
			}
		}
		if len(filteredDependencies) == len(dependencies) {
			continue
		}

		newLine := recipePrefix
		if len(filteredDependencies) > 0 {
			newLine += " " + strings.Join(filteredDependencies, " ")
		}
		lines[i] = newLine
		changed = true
	}

	if !changed {
		return nil
	}

	newContent := strings.Join(lines, "\n")
	//nolint:gosec // G306: preserving original file permissions is intentional
	if err := os.WriteFile(justfilePath, []byte(newContent), info.Mode().Perm()); err != nil {
		return fmt.Errorf("failed to write justfile: %w", err)
	}

	return nil
}

func removeVersioningSupport() error {
	fmt.Println("  Removing versioning support files...")

	filesToRemove := []string{
		".github/scripts/release-notes.bash",
		".github/release-drafter.yml",
		".github/workflows/pr-autolabeler.yml",
		".github/workflows/release-drafter.yml",
	}

	for _, file := range filesToRemove {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to remove %s: %w", file, err)
		}
	}

	return removeReleaseNotesCheck()
}

func removeReleaseNotesCheck() error {
	workflowPath := ".github/workflows/pr-check.yml"

	content, err := os.ReadFile(workflowPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", workflowPath, err)
	}

	info, err := os.Stat(workflowPath)
	if err != nil {
		return fmt.Errorf("failed to inspect %s: %w", workflowPath, err)
	}

	newContent, changed := removeReleaseNotesCheckJob(string(content))
	if !changed {
		return nil
	}

	//nolint:gosec // G306: preserving original file permissions is intentional
	if err := os.WriteFile(workflowPath, []byte(newContent), info.Mode().Perm()); err != nil {
		return fmt.Errorf("failed to write %s: %w", workflowPath, err)
	}

	return nil
}

func removeReleaseNotesCheckJob(content string) (string, bool) {
	lines := strings.Split(content, "\n")
	newLines := make([]string, 0, len(lines))
	inReleaseNotesJob := false
	removed := false

	for _, line := range lines {
		if line == "  release-notes-check:" {
			inReleaseNotesJob = true
			removed = true
			continue
		}

		if inReleaseNotesJob {
			nextJob := strings.HasPrefix(line, "  ") &&
				!strings.HasPrefix(line, "    ") &&
				strings.TrimSpace(line) != ""
			if !nextJob {
				continue
			}
			inReleaseNotesJob = false
		}

		newLines = append(newLines, line)
	}

	if !removed {
		return content, false
	}

	return strings.TrimRight(strings.Join(newLines, "\n"), "\n") + "\n", true
}

func renameCmd(repoName string, stage bool) error {
	oldPath := templateCmdDir
	newPath := filepath.Join("cmd", repoName)

	_, err := os.Stat(oldPath)
	if errors.Is(err, fs.ErrNotExist) {
		if _, newErr := os.Stat(newPath); newErr == nil {
			fmt.Printf("  Directory %s already exists, skipping rename\n", newPath)
			return nil
		} else if !errors.Is(newErr, fs.ErrNotExist) {
			return fmt.Errorf("failed to check %s: %w", newPath, newErr)
		}
		return fmt.Errorf("expected directory %s does not exist", oldPath)
	}
	if err != nil {
		return fmt.Errorf("failed to check %s: %w", oldPath, err)
	}
	if oldPath == newPath {
		return nil
	}

	fmt.Printf("  Renaming %s to %s...\n", oldPath, newPath)
	if stage {
		_, err := gitOutput("mv", "--", oldPath, newPath)
		return err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("rename %s to %s: %w", oldPath, newPath, err)
	}
	return nil
}

func replacePlaceholders(accountName, repoName string) error {
	fmt.Println("  Replacing placeholders in files...")
	replacer := strings.NewReplacer("x-github-account-name", accountName, "x-repo-name", repoName)

	return filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walking %s: %w", path, err)
		}

		if d.IsDir() {
			if path == ".git" || path == "bootstrap" {
				return filepath.SkipDir
			}
			return nil
		}

		// WalkDir does not follow symlinks; skip them to avoid modifying files outside the project tree.
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("failed to stat %s: %w", path, err)
		}

		//nolint:gosec // G304: path comes from WalkDir over a known project root
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", path, err)
		}

		strContent := string(content)
		if !strings.Contains(strContent, "x-github-account-name") && !strings.Contains(strContent, "x-repo-name") {
			return nil
		}

		strContent = replacer.Replace(strContent)

		//nolint:gosec // G306: preserving original file permissions; symlinks already skipped above
		if err := os.WriteFile(path, []byte(strContent), info.Mode().Perm()); err != nil {
			return fmt.Errorf("failed to write %s: %w", path, err)
		}

		return nil
	})
}

func cleanupBootstrapFiles(repoName string) error {
	fmt.Println("  Cleaning up bootstrap files...")

	dirsToRemove := []string{
		"bootstrap",
		"test",
	}
	for _, dir := range dirsToRemove {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("failed to remove %s: %w", dir, err)
		}
	}

	filesToRemove := []string{
		"gitsync.json",
	}
	for _, file := range filesToRemove {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to remove %s: %w", file, err)
		}
	}

	err := removeJustfileRecipes(func(line string) bool {
		return line == "# Bootstrap the project from the template" ||
			line == "# Run bootstrap tests" ||
			line == "# Run bootstrap linters"
	})
	if err != nil {
		return fmt.Errorf("failed to remove bootstrap recipes from justfile: %w", err)
	}

	if err := removeJustfileRecipeDependency("test", "test-bootstrap"); err != nil {
		return fmt.Errorf("failed to remove bootstrap test dependency from justfile: %w", err)
	}
	if err := removeJustfileRecipeDependency("check-lint", "check-lint-bootstrap"); err != nil {
		return fmt.Errorf("failed to remove bootstrap lint dependency from justfile: %w", err)
	}

	readme := fmt.Sprintf("# %s\n\nTODO\n", repoName)
	//nolint:gosec // G306: 0o644 is intentional for non-executable text files
	if err := os.WriteFile("README.md", []byte(readme), 0o644); err != nil {
		return fmt.Errorf("failed to write README.md: %w", err)
	}

	return nil
}
