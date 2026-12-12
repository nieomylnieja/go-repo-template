package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const templateRepositoryQuery = `
query($owner: String!, $name: String!, $protections: Boolean!, $details: Boolean!, $endCursor: String) {
  repository(owner: $owner, name: $name) {
    id
    nameWithOwner
    templateRepository { nameWithOwner }
    branchProtectionRules(first: 50, after: $endCursor) @include(if: $protections) {
      pageInfo { hasNextPage endCursor }
      nodes {
        pattern
        ... @include(if: $details) {
          databaseId
          allowsDeletions
          allowsForcePushes
          blocksCreations
          dismissesStaleReviews
          isAdminEnforced
          lockAllowsFetchAndMerge
          lockBranch
          requireLastPushApproval
          requiredApprovingReviewCount
          requiredDeploymentEnvironments
          requiredStatusChecks { context app { id } }
          requiresApprovingReviews
          requiresCodeOwnerReviews
          requiresCommitSignatures
          requiresConversationResolution
          requiresDeployments
          requiresLinearHistory
          requiresStatusChecks
          requiresStrictStatusChecks
          restrictsPushes
          restrictsReviewDismissals
          bypassForcePushActorIds: bypassForcePushAllowances(first: 100) { ...ProtectionActors }
          bypassPullRequestActorIds: bypassPullRequestAllowances(first: 100) { ...PullRequestActors }
          pushActorIds: pushAllowances(first: 100) { ...PushActors }
          reviewDismissalActorIds: reviewDismissalAllowances(first: 100) { ...ReviewDismissalActors }
        }
      }
    }
  }
}
fragment ProtectionActors on BypassForcePushAllowanceConnection {
  pageInfo { hasNextPage }
  nodes { actor { ...ActorID } }
}
fragment PullRequestActors on BypassPullRequestAllowanceConnection {
  pageInfo { hasNextPage }
  nodes { actor { ...ActorID } }
}
fragment PushActors on PushAllowanceConnection {
  pageInfo { hasNextPage }
  nodes { actor { ...ActorID } }
}
fragment ReviewDismissalActors on ReviewDismissalAllowanceConnection {
  pageInfo { hasNextPage }
  nodes { actor { ...ActorID } }
}
fragment ActorID on Node { id }
`

const createBranchProtectionMutation = `
mutation($input: CreateBranchProtectionRuleInput!) {
  createBranchProtectionRule(input: $input) { branchProtectionRule { id } }
}
`

type templateCopy struct {
	destination string
	requests    []githubWrite
}

type githubWrite struct {
	label    string
	endpoint string
	method   string
	body     []byte
}

type protectionRepository struct {
	ID                 string
	NameWithOwner      string
	TemplateRepository *struct{ NameWithOwner string }
	BranchProtections  struct {
		Nodes []map[string]json.RawMessage
	} `json:"branchProtectionRules"`
}

type rulesetSummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type rulesetDefinition struct {
	Name         string          `json:"name"`
	Target       string          `json:"target"`
	Enforcement  string          `json:"enforcement"`
	BypassActors json.RawMessage `json:"bypass_actors"`
	Conditions   json.RawMessage `json:"conditions,omitempty"`
	Rules        json.RawMessage `json:"rules"`
}

func prepareTemplateCopy(cfg *config) (templateCopy, error) {
	if _, err := findExecutable("gh"); err != nil {
		return templateCopy{}, fmt.Errorf("GitHub CLI (gh) is required to copy template settings: %w", err)
	}
	destination, err := readTemplateRepository(cfg.accountName, cfg.repoName, cfg.copyProtections, false)
	if err != nil {
		return templateCopy{}, err
	}
	if destination.TemplateRepository == nil {
		return templateCopy{}, fmt.Errorf("GitHub has no template repository for %s", destination.NameWithOwner)
	}
	sourceName := destination.TemplateRepository.NameWithOwner
	sourceOwner, sourceRepo := splitRepositoryName(sourceName)
	if sourceOwner == "" {
		return templateCopy{}, fmt.Errorf("invalid GitHub template repository %q", sourceName)
	}
	fmt.Printf("  Copying GitHub template configuration from %s to %s\n", sourceName, destination.NameWithOwner)
	plan := templateCopy{destination: destination.NameWithOwner}
	if cfg.copySettings {
		if err := plan.addRepositorySettings(sourceName, destination.ID); err != nil {
			return templateCopy{}, err
		}
	}
	if !cfg.copyProtections {
		return plan, nil
	}

	source, err := readTemplateRepository(sourceOwner, sourceRepo, true, true)
	if err != nil {
		return templateCopy{}, err
	}
	if err := plan.addRulesets(source.NameWithOwner); err != nil {
		return templateCopy{}, err
	}
	if err := plan.addBranchProtections(source, destination); err != nil {
		return templateCopy{}, err
	}
	return plan, nil
}

func readTemplateRepository(owner, repo string, protections, details bool) (*protectionRepository, error) {
	var pages []struct {
		Data struct{ Repository *protectionRepository }
	}
	err := githubAPI(&pages, "", "graphql", "--paginate", "--slurp",
		"-f", "query="+templateRepositoryQuery,
		"-f", "owner="+owner,
		"-f", "name="+repo,
		"-F", fmt.Sprintf("protections=%t", protections),
		"-F", fmt.Sprintf("details=%t", details),
	)
	if err != nil {
		return nil, fmt.Errorf("read GitHub repository %s/%s: %w", owner, repo, err)
	}
	var result *protectionRepository
	for _, page := range pages {
		if page.Data.Repository == nil || page.Data.Repository.ID == "" || page.Data.Repository.NameWithOwner == "" {
			return nil, fmt.Errorf("GitHub did not return repository %s/%s", owner, repo)
		}
		if result == nil {
			result = page.Data.Repository
			continue
		}
		result.BranchProtections.Nodes = append(
			result.BranchProtections.Nodes,
			page.Data.Repository.BranchProtections.Nodes...,
		)
	}
	if result == nil {
		return nil, fmt.Errorf("GitHub did not return repository %s/%s", owner, repo)
	}
	return result, nil
}

func (plan *templateCopy) addRulesets(source string) error {
	sourceEndpoint := repositoryAPIPath(source) + "/rulesets"
	destinationEndpoint := repositoryAPIPath(plan.destination) + "/rulesets"
	const query = "?includes_parents=false&per_page=100"
	sourceRulesets, err := githubList[rulesetSummary](sourceEndpoint + query)
	if err != nil || len(sourceRulesets) == 0 {
		return err
	}
	destinationRulesets, err := githubList[rulesetSummary](destinationEndpoint + query)
	if err != nil {
		return err
	}
	existing := make(map[string]bool, len(destinationRulesets))
	for _, ruleset := range destinationRulesets {
		existing[strings.ToLower(ruleset.Name)] = true
	}
	for _, ruleset := range sourceRulesets {
		label := fmt.Sprintf("ruleset %q", ruleset.Name)
		if existing[strings.ToLower(ruleset.Name)] {
			fmt.Printf("  Skipped existing %s\n", label)
			continue
		}
		var definition rulesetDefinition
		endpoint := fmt.Sprintf("%s/%d?includes_parents=false", sourceEndpoint, ruleset.ID)
		if err := githubAPI(&definition, "", endpoint); err != nil {
			return fmt.Errorf("read %s: %w", label, err)
		}
		if len(definition.BypassActors) == 0 {
			return fmt.Errorf("read %s: GitHub requires write access to show its bypass list", label)
		}
		if err := plan.add("POST", label, destinationEndpoint, definition); err != nil {
			return err
		}
		existing[strings.ToLower(ruleset.Name)] = true
	}
	return nil
}

func repositoryAPIPath(repository string) string {
	owner, repo := splitRepositoryName(repository)
	return "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func githubList[T any](endpoint string) ([]T, error) {
	var pages [][]T
	if err := githubAPI(&pages, "", endpoint, "--paginate", "--slurp"); err != nil {
		return nil, fmt.Errorf("list %s: %w", endpoint, err)
	}
	return slices.Concat(pages...), nil
}

func (plan *templateCopy) addBranchProtections(source, destination *protectionRepository) error {
	existing := make(map[string]bool, len(destination.BranchProtections.Nodes))
	for _, rule := range destination.BranchProtections.Nodes {
		existing[string(rule["pattern"])] = true
	}
	// Older classic rules take precedence when wildcard patterns overlap.
	slices.SortStableFunc(source.BranchProtections.Nodes, func(a, b map[string]json.RawMessage) int {
		aID, _ := strconv.ParseInt(string(a["databaseId"]), 10, 64)
		bID, _ := strconv.ParseInt(string(b["databaseId"]), 10, 64)
		return cmp.Compare(aID, bID)
	})
	for _, rule := range source.BranchProtections.Nodes {
		pattern := string(rule["pattern"])
		label := "branch protection for " + pattern
		if existing[pattern] {
			fmt.Printf("  Skipped existing %s\n", label)
			continue
		}
		if err := prepareBranchProtection(rule, destination.ID); err != nil {
			return fmt.Errorf("read %s: %w", label, err)
		}
		request := struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}{createBranchProtectionMutation, map[string]any{"input": rule}}
		if err := plan.add("POST", label, "graphql", request); err != nil {
			return err
		}
		existing[pattern] = true
	}
	return nil
}

func prepareBranchProtection(rule map[string]json.RawMessage, destinationID string) error {
	delete(rule, "databaseId")
	for _, field := range []string{
		"bypassForcePushActorIds", "bypassPullRequestActorIds", "pushActorIds", "reviewDismissalActorIds",
	} {
		var allowances struct {
			PageInfo struct{ HasNextPage bool }
			Nodes    []struct{ Actor *struct{ ID string } }
		}
		if err := json.Unmarshal(rule[field], &allowances); err != nil {
			return fmt.Errorf("decode %s: %w", field, err)
		}
		if allowances.PageInfo.HasNextPage {
			return fmt.Errorf("%s has more than 100 entries", field)
		}
		ids := make([]string, 0, len(allowances.Nodes))
		for _, allowance := range allowances.Nodes {
			if allowance.Actor == nil || allowance.Actor.ID == "" {
				return fmt.Errorf("%s contains an actor GitHub did not identify", field)
			}
			ids = append(ids, allowance.Actor.ID)
		}
		rule[field], _ = json.Marshal(ids)
	}

	var checks []struct {
		Context string
		App     *struct{ ID string }
	}
	if err := json.Unmarshal(rule["requiredStatusChecks"], &checks); err != nil {
		return fmt.Errorf("decode required status checks: %w", err)
	}
	type statusCheck struct {
		Context string `json:"context"`
		AppID   string `json:"appId"`
	}
	input := make([]statusCheck, 0, len(checks))
	for _, check := range checks {
		appID := "any"
		if check.App != nil {
			appID = check.App.ID
		}
		input = append(input, statusCheck{Context: check.Context, AppID: appID})
	}
	rule["requiredStatusChecks"], _ = json.Marshal(input)
	rule["repositoryId"], _ = json.Marshal(destinationID)
	return nil
}

func (plan *templateCopy) add(method, label, endpoint string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s: %w", label, err)
	}
	plan.requests = append(plan.requests, githubWrite{method: method, label: label, endpoint: endpoint, body: body})
	return nil
}

func (plan templateCopy) apply() error {
	if plan.destination == "" {
		return nil
	}
	for _, request := range plan.requests {
		verb, pastTense := "update", "Updated"
		if request.method == "POST" {
			verb, pastTense = "create", "Created"
		}
		err := githubAPI(
			nil,
			string(request.body),
			request.endpoint,
			"--method",
			request.method,
			"--input",
			"-",
		)
		if err != nil {
			return fmt.Errorf("%s %s in %s: %w", verb, request.label, plan.destination, err)
		}
		fmt.Printf("  %s %s\n", pastTense, request.label)
	}
	if len(plan.requests) == 0 {
		fmt.Println("  No GitHub template configuration to apply")
	}
	return nil
}

func githubAPI(result any, stdin string, args ...string) error {
	args = append([]string{"api", "--hostname", "github.com"}, args...)
	output, err := runGitHubCommand(stdin, "gh", args...)
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, detail)
	}
	if result != nil {
		if err := json.Unmarshal(output, result); err != nil {
			return fmt.Errorf("decode GitHub response: %w", err)
		}
	}
	return nil
}
