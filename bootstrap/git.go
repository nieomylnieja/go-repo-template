package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

type historyReset struct {
	branch     string
	localHead  string
	remoteHead string
	pushURL    string
}

func prepareHistoryReset(accountName, repoName string) (*historyReset, error) {
	root, err := gitOutput("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("get bootstrap project directory: %w", err)
	}
	if root != cwd {
		return nil, errors.New("run bootstrap from the repository's bootstrap directory")
	}
	branch, err := gitOutput("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("check out a branch before resetting history: %w", err)
	}
	localHead, err := gitOutput("rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	status, err := gitOutput("status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	if status != "" {
		return nil, errors.New("commit or stash local changes before resetting history")
	}
	for _, identity := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := gitOutput("var", identity); err != nil {
			return nil, fmt.Errorf("configure Git author and committer information: %w", err)
		}
	}

	pushURL, err := gitOutput("remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return nil, err
	}
	owner, repo := parseGitHubRepository(pushURL)
	if strings.ContainsRune(pushURL, '\n') || !strings.EqualFold(owner, accountName) ||
		!strings.EqualFold(repo, repoName) {
		return nil, fmt.Errorf("origin must have one push URL for %s/%s", accountName, repoName)
	}
	remoteRef, err := gitOutput("ls-remote", "--refs", "--", pushURL, branch)
	if err != nil {
		return nil, err
	}
	var remoteHead string
	for line := range strings.SplitSeq(remoteRef, "\n") {
		oid, ref, _ := strings.Cut(line, "\t")
		if ref == branch {
			remoteHead = oid
			break
		}
	}
	if remoteHead != "" && remoteHead != localHead {
		if _, err := gitOutput("merge-base", "--is-ancestor", remoteHead, localHead); err != nil {
			return nil, fmt.Errorf("fetch and integrate origin/%s before resetting history: %w",
				strings.TrimPrefix(branch, "refs/heads/"), err)
		}
	}

	return &historyReset{branch: branch, localHead: localHead, remoteHead: remoteHead, pushURL: pushURL}, nil
}

func (reset *historyReset) push() error {
	branch, err := gitOutput("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return err
	}
	head, err := gitOutput("rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if branch != reset.branch || head != reset.localHead {
		return errors.New("the local branch changed during bootstrap")
	}
	if _, err := gitOutput("add", "--update", "--", "."); err != nil {
		return err
	}
	if _, err := gitOutput("add", "--", "README.md"); err != nil {
		return err
	}
	tree, err := gitOutput("write-tree")
	if err != nil {
		return err
	}
	sign, err := gitOutput("config", "--type=bool", "--default=false", "--get", "commit.gpgSign")
	if err != nil {
		return err
	}
	commitArgs := []string{"commit-tree", tree, "-m", "Bootstrap project"}
	if sign == "true" {
		commitArgs = append(commitArgs, "-S")
	}
	commit, err := gitOutput(commitArgs...)
	if err != nil {
		return err
	}

	pushURL, err := gitOutput("remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return err
	}
	if pushURL != reset.pushURL {
		return errors.New("the origin push URL changed during bootstrap")
	}

	// Use the named remote so Git honors its configured push URL.
	lease := "--force-with-lease=" + reset.branch + ":" + reset.remoteHead
	refspec := commit + ":" + reset.branch
	if _, err := gitOutput("push", "--no-follow-tags", lease, "--", "origin", refspec); err != nil {
		return fmt.Errorf("push bootstrap commit %s: %w", commit, err)
	}
	if _, err := gitOutput("update-ref", "-m", "Bootstrap project", reset.branch, commit, reset.localHead); err != nil {
		return fmt.Errorf("pushed bootstrap commit %s to origin but could not update the local branch: %w", commit, err)
	}

	fmt.Printf("  Pushed bootstrap commit to origin/%s\n", strings.TrimPrefix(reset.branch, "refs/heads/"))
	return nil
}

func gitOutput(args ...string) (string, error) {
	output, err := runGitCommand("", "git", args...)
	detail := strings.TrimSpace(string(output))
	if err != nil {
		if detail == "" {
			return "", fmt.Errorf("git %s: %w", args[0], err)
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, detail)
	}
	return detail, nil
}
