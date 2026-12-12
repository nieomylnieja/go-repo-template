package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type githubSettings map[string]json.RawMessage

type repositoryLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

type actionsPolicySummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type actionsPolicyDefinition struct {
	Name        string                     `json:"name"`
	Enforcement string                     `json:"enforcement"`
	Conditions  map[string]json.RawMessage `json:"conditions,omitempty"`
	Rules       json.RawMessage            `json:"rules"`
}

func (plan *templateCopy) addRepositorySettings(source, destinationID string) error {
	src := repositoryAPIPath(source)
	dst := repositoryAPIPath(plan.destination)
	sourceSettings, destinationSettings, err := readGitHubSettings(src, dst)
	if err != nil {
		return err
	}
	if err := plan.addRepositoryDefaults(dst, destinationID, sourceSettings, destinationSettings); err != nil {
		return err
	}
	if err := plan.addLabels(src, dst); err != nil {
		return err
	}
	if err := plan.addTopics(dst, sourceSettings["topics"], destinationSettings["topics"]); err != nil {
		return err
	}
	if err := plan.addActionsPolicies(
		src,
		dst,
		sourceSettings["visibility"],
		destinationSettings["visibility"],
	); err != nil {
		return err
	}
	return plan.addActionsExecutionPolicies(src, dst)
}

func (plan *templateCopy) addRepositoryDefaults(
	destination, destinationID string,
	source, existing githubSettings,
) error {
	updates := make(githubSettings)
	for _, field := range []string{
		"allow_merge_commit", "allow_squash_merge", "allow_rebase_merge", "allow_auto_merge",
		"allow_update_branch", "delete_branch_on_merge", "web_commit_signoff_required",
		"has_issues", "has_projects", "has_wiki", "has_discussions", "has_pull_requests",
	} {
		if source.differs(existing, field) {
			updates[field] = source[field]
		}
	}
	if string(source["has_pull_requests"]) == "true" && source.differs(existing, "pull_request_creation_policy") {
		updates["pull_request_creation_policy"] = source["pull_request_creation_policy"]
	}
	copyMergeFormat(updates, source, existing, "allow_merge_commit", "merge")
	copyMergeFormat(updates, source, existing, "allow_squash_merge", "squash_merge")

	if source.differs(existing, "default_branch") {
		var branch string
		if err := json.Unmarshal(source["default_branch"], &branch); err != nil {
			return fmt.Errorf("decode template default branch: %w", err)
		}
		exists, err := githubBranchExists(destinationID, branch)
		if err != nil {
			return fmt.Errorf("check destination branch %q: %w", branch, err)
		}
		if exists {
			updates["default_branch"] = source["default_branch"]
		} else {
			fmt.Printf("  Skipped default branch %q because it does not exist on the destination\n", branch)
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return plan.add("PATCH", "repository defaults", destination, updates)
}

func copyMergeFormat(updates, source, existing githubSettings, enabledField, prefix string) {
	title, message := prefix+"_commit_title", prefix+"_commit_message"
	if string(source[enabledField]) != "true" || !source.has(title) || !source.has(message) {
		return
	}
	// GitHub requires the title and message together. Apply both when enabling the merge method.
	if source.differs(existing, enabledField) || source.differs(existing, title) || source.differs(existing, message) {
		updates[title], updates[message] = source[title], source[message]
	}
}

func githubBranchExists(repositoryID, branch string) (bool, error) {
	const query = `query($id: ID!, $ref: String!) {
  node(id: $id) { ... on Repository { ref(qualifiedName: $ref) { id } } }
}`
	var result struct {
		Data struct {
			Node *struct{ Ref *struct{ ID string } }
		}
	}
	err := githubAPI(&result, "", "graphql",
		"-f", "query="+query, "-f", "id="+repositoryID, "-f", "ref=refs/heads/"+branch)
	if err != nil {
		return false, err
	}
	if result.Data.Node == nil {
		return false, fmt.Errorf("GitHub did not return repository %s", repositoryID)
	}
	return result.Data.Node.Ref != nil, nil
}

func (plan *templateCopy) addLabels(source, destination string) error {
	const query = "/labels?per_page=100"
	labels, err := githubList[repositoryLabel](source + query)
	if err != nil || len(labels) == 0 {
		return err
	}
	destinationLabels, err := githubList[repositoryLabel](destination + query)
	if err != nil {
		return err
	}
	existing := make(map[string]repositoryLabel, len(destinationLabels))
	for _, label := range destinationLabels {
		existing[strings.ToLower(label.Name)] = label
	}
	for _, label := range labels {
		description := fmt.Sprintf("label %q", label.Name)
		current, found := existing[strings.ToLower(label.Name)]
		if !found {
			if err := plan.add("POST", description, destination+"/labels", label); err != nil {
				return err
			}
			continue
		}
		if current.Color != label.Color || current.Description != label.Description {
			update := struct {
				Color       string `json:"color"`
				Description string `json:"description"`
			}{label.Color, label.Description}
			endpoint := destination + "/labels/" + url.PathEscape(current.Name)
			if err := plan.add("PATCH", description, endpoint, update); err != nil {
				return err
			}
		}
	}
	return nil
}

func (plan *templateCopy) addTopics(destination string, source, existing json.RawMessage) error {
	var topics, current []string
	if err := json.Unmarshal(source, &topics); err != nil {
		return fmt.Errorf("decode template topics: %w", err)
	}
	if len(topics) == 0 {
		return nil
	}
	if err := json.Unmarshal(existing, &current); err != nil {
		return fmt.Errorf("decode destination topics: %w", err)
	}
	seen := make(map[string]bool, len(current))
	for _, topic := range current {
		seen[topic] = true
	}
	originalCount := len(current)
	for _, topic := range topics {
		if !seen[topic] {
			current = append(current, topic)
			seen[topic] = true
		}
	}
	if len(current) == originalCount {
		return nil
	}
	const topicLimit = 20
	if len(current) > topicLimit {
		return fmt.Errorf("copying template topics would exceed GitHub's limit of %d topics", topicLimit)
	}
	return plan.add("PUT", "repository topics", destination+"/topics", map[string][]string{"names": current})
}

func (plan *templateCopy) addActionsExecutionPolicies(source, destination string) error {
	source += "/actions/policies"
	destination += "/actions/policies"
	const query = "?has_parents=false&per_page=100"
	policies, err := listActionsPolicies(source + query)
	if err != nil || len(policies) == 0 {
		return err
	}
	destinationPolicies, err := listActionsPolicies(destination + query)
	if err != nil {
		return err
	}
	existing := make(map[string]bool, len(destinationPolicies))
	for _, policy := range destinationPolicies {
		existing[strings.ToLower(policy.Name)] = true
	}
	for _, policy := range policies {
		label := fmt.Sprintf("Actions policy %q", policy.Name)
		if existing[strings.ToLower(policy.Name)] {
			fmt.Printf("  Skipped existing %s\n", label)
			continue
		}
		var definition actionsPolicyDefinition
		endpoint := fmt.Sprintf("%s/%d", source, policy.ID)
		if err := githubAPI(&definition, "", endpoint); err != nil {
			return fmt.Errorf("read %s: %w", label, err)
		}
		if raw, found := definition.Conditions["workflow_path"]; found {
			var paths struct {
				Include []string `json:"include"`
				Exclude []string `json:"exclude"`
			}
			if err := json.Unmarshal(raw, &paths); err != nil {
				return fmt.Errorf("decode workflow paths for %s: %w", label, err)
			}
			// GitHub returns empty paths for all workflows but rejects them on creation.
			if len(paths.Include) == 0 && len(paths.Exclude) == 0 {
				delete(definition.Conditions, "workflow_path")
			}
		}
		if err := plan.add("POST", label, destination, definition); err != nil {
			return err
		}
		existing[strings.ToLower(policy.Name)] = true
	}
	return nil
}

func listActionsPolicies(endpoint string) ([]actionsPolicySummary, error) {
	var pages []struct {
		Policies []actionsPolicySummary `json:"policies"`
	}
	if err := githubAPI(&pages, "", endpoint, "--paginate", "--slurp"); err != nil {
		return nil, fmt.Errorf("list %s: %w", endpoint, err)
	}
	var policies []actionsPolicySummary
	for _, page := range pages {
		policies = append(policies, page.Policies...)
	}
	return policies, nil
}

func (plan *templateCopy) addActionsPolicies(
	source, destination string,
	sourceVisibility, destinationVisibility json.RawMessage,
) error {
	source += "/actions/permissions"
	destination += "/actions/permissions"
	policy, existing, err := readGitHubSettings(source, destination)
	if err != nil {
		return err
	}
	if err := plan.addPolicy(destination, "Actions permissions", policy, existing,
		"enabled", "allowed_actions", "sha_pinning_required"); err != nil {
		return err
	}
	if string(policy["enabled"]) != "true" {
		return nil
	}
	if string(policy["allowed_actions"]) == `"selected"` {
		selected := string(existing["allowed_actions"]) == `"selected"`
		if err := plan.addActionsAllowlist(source, destination, selected); err != nil {
			return err
		}
	}
	if err := plan.copyPolicy(source, destination, "/workflow", "Actions workflow permissions",
		"default_workflow_permissions", "can_approve_pull_request_reviews"); err != nil {
		return err
	}
	switch {
	case string(sourceVisibility) == `"public"` && string(destinationVisibility) == `"public"`:
		return plan.copyPolicy(source, destination, "/fork-pr-contributor-approval", "fork PR approval policy",
			"approval_policy")
	case string(sourceVisibility) == `"private"` && string(destinationVisibility) == `"private"`:
		return plan.copyPolicy(
			source, destination, "/fork-pr-workflows-private-repos", "private fork PR workflow policy",
			"run_workflows_from_fork_pull_requests", "send_write_tokens_to_workflows",
			"send_secrets_and_variables", "require_approval_for_fork_pr_workflows",
		)
	default:
		return nil
	}
}

func (plan *templateCopy) addActionsAllowlist(source, destination string, selected bool) error {
	source += "/selected-actions"
	destination += "/selected-actions"
	var policy, existing githubSettings
	if err := githubAPI(&policy, "", source); err != nil {
		return fmt.Errorf("read %s: %w", source, err)
	}
	// GitHub serves this endpoint only when the repository already uses selected actions.
	if selected {
		if err := githubAPI(&existing, "", destination); err != nil {
			return fmt.Errorf("read %s: %w", destination, err)
		}
	}
	return plan.addPolicy(destination, "Actions allowlist", policy, existing,
		"github_owned_allowed", "verified_allowed", "patterns_allowed")
}

func (plan *templateCopy) copyPolicy(source, destination, suffix, label string, fields ...string) error {
	policy, existing, err := readGitHubSettings(source+suffix, destination+suffix)
	if err != nil {
		return err
	}
	return plan.addPolicy(destination+suffix, label, policy, existing, fields...)
}

func (plan *templateCopy) addPolicy(
	destination, label string,
	source, existing githubSettings,
	fields ...string,
) error {
	payload := make(githubSettings)
	changed := false
	for _, field := range fields {
		if source.has(field) {
			payload[field] = source[field]
			changed = changed || source.differs(existing, field)
		}
	}
	if !changed {
		return nil
	}
	return plan.add("PUT", label, destination, payload)
}

func readGitHubSettings(source, destination string) (sourceSettings, destinationSettings githubSettings, err error) {
	if err := githubAPI(&sourceSettings, "", source); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", source, err)
	}
	if err := githubAPI(&destinationSettings, "", destination); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", destination, err)
	}
	return sourceSettings, destinationSettings, nil
}

func (settings githubSettings) has(field string) bool {
	return len(settings[field]) > 0 && string(settings[field]) != "null"
}

func (settings githubSettings) differs(existing githubSettings, field string) bool {
	return settings.has(field) && !bytes.Equal(settings[field], existing[field])
}
