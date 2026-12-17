// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package jobparser

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"gitea.dev/actionslib/pkg/model"

	"go.yaml.in/yaml/v4"
)

// ManualValidationUses is the job-level `uses:` of a job that pauses its run until a user approves or rejects it.
// It runs on the server, like Azure Pipelines' ManualValidation task, so it never reaches a runner.
const ManualValidationUses = "gitea/manual-validation"

// IsManualValidationUses reports whether a job-level `uses:` declares a manual validation job.
func IsManualValidationUses(uses string) bool {
	return uses == ManualValidationUses
}

// ManualValidation is the evaluated `with:` of a manual validation job.
type ManualValidation struct {
	Instructions string
	// Approvers lists user names and "org/team" names allowed to decide, anyone who can write to Actions when empty.
	Approvers []string
	// TimeoutMinutes is how long the validation waits for a user, forever when 0.
	TimeoutMinutes int64
	// ResumeOnTimeout approves an expired validation instead of rejecting it.
	ResumeOnTimeout bool
	// CreateIssue opens an issue from which the approvers can decide.
	CreateIssue bool
	// IssueTitle and IssueBody replace the default title and body of the issue.
	IssueTitle, IssueBody string
	// Messages and JobMessages replace the default text of the validation panel of the issue and of the job, by validation state.
	Messages, JobMessages map[string]string
	// CloseComments replace the default comment that closes the issue, by validation state.
	CloseComments map[string]string
}

// The states of a validation, which pick the message and the close comment.
const (
	ManualValidationPending   = "pending"
	ManualValidationApproved  = "approved"
	ManualValidationRejected  = "rejected"
	ManualValidationExpired   = "expired"
	ManualValidationCancelled = "cancelled" // the job ended without a decision
)

var manualValidationStates = []string{ManualValidationPending, ManualValidationApproved, ManualValidationRejected, ManualValidationExpired, ManualValidationCancelled}

// ResolveManualValidation checks a manual validation job and evaluates its `with:` against its own contexts.
func ResolveManualValidation(jobID string, job *Job, gitCtx map[string]any, results map[string]*JobResult, vars map[string]string, inputs map[string]any) (*ManualValidation, error) {
	if len(job.RunsOn()) > 0 || job.RunsOnGroup() != "" || len(job.Steps) > 0 { // a stored job always has a runs-on node, maybe empty
		return nil, errors.New("a manual validation job cannot have runs-on or steps")
	}
	if job.With.Kind != 0 && job.With.Kind != yaml.MappingNode {
		return nil, errors.New("manual validation with must be a mapping")
	}
	evaluator, err := newJobEvaluator(jobID, job, gitCtx, results, vars, inputs)
	if err != nil {
		return nil, fmt.Errorf("ResolveManualValidation: %w", err)
	}
	var with map[string]any
	if err := model.DecodeEvaluated("with", job.With, evaluator.EvaluateYamlNode, &with); err != nil {
		return nil, err
	}
	ret := &ManualValidation{}
	for name, value := range with {
		switch strings.ToLower(name) {
		case "instructions":
			ret.Instructions = fmt.Sprint(value)
		case "approvers":
			if ret.Approvers, err = parseApprovers(value); err != nil {
				return nil, err
			}
		case "timeout-minutes":
			if ret.TimeoutMinutes, err = parseTimeoutMinutes(value); err != nil {
				return nil, err
			}
		case "on-timeout":
			switch value {
			case "reject":
			case "resume":
				ret.ResumeOnTimeout = true
			default:
				return nil, fmt.Errorf("on-timeout: expected reject or resume, got %v", value)
			}
		case "issue-title":
			ret.IssueTitle = fmt.Sprint(value)
		case "issue-body":
			ret.IssueBody = fmt.Sprint(value)
		case "message":
			if ret.Messages, err = parseStateTemplates("message", value, manualValidationStates); err != nil {
				return nil, err
			}
		case "job-message":
			if ret.JobMessages, err = parseStateTemplates("job-message", value, manualValidationStates); err != nil {
				return nil, err
			}
		case "close-comment":
			if ret.CloseComments, err = parseStateTemplates("close-comment", value, manualValidationStates[1:]); err != nil {
				return nil, err
			}
		case "create-issue":
			switch value {
			case true, "true":
				ret.CreateIssue = true
			case false, "false":
			default:
				return nil, fmt.Errorf("create-issue: expected true or false, got %v", value)
			}
		default:
			return nil, fmt.Errorf("unknown manual validation input %q", name)
		}
	}
	if !ret.CreateIssue && (ret.IssueTitle != "" || ret.IssueBody != "" || len(ret.CloseComments) > 0) {
		return nil, errors.New("issue-title, issue-body and close-comment need create-issue: true")
	}
	return ret, nil
}

// parseStateTemplates accepts one template for every state, or a mapping from some states to their template.
func parseStateTemplates(input string, value any, states []string) (map[string]string, error) {
	templates := map[string]string{}
	switch v := value.(type) {
	case string:
		for _, state := range states {
			templates[state] = v
		}
	case map[string]any:
		for state, tpl := range v {
			if !slices.Contains(states, state) {
				return nil, fmt.Errorf("%s: unknown state %q, expected one of %s", input, state, strings.Join(states, ", "))
			}
			templates[state] = fmt.Sprint(tpl)
		}
	default:
		return nil, fmt.Errorf("%s: expected a string or a mapping of states, got %T", input, value)
	}
	return templates, nil
}

// parseApprovers accepts a list or a string separated by commas or new lines, as Azure Pipelines does.
func parseApprovers(value any) ([]string, error) {
	var items []string
	switch v := value.(type) {
	case string:
		items = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' })
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("approvers: expected a string, got %T", item)
			}
			items = append(items, s)
		}
	default:
		return nil, fmt.Errorf("approvers: expected a string or a list, got %T", value)
	}
	approvers := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			approvers = append(approvers, item)
		}
	}
	return approvers, nil
}

// parseTimeoutMinutes accepts a literal number or one returned by an expression.
func parseTimeoutMinutes(value any) (int64, error) {
	var minutes float64
	switch v := value.(type) {
	case int:
		minutes = float64(v)
	case int64:
		minutes = float64(v)
	case uint64:
		minutes = float64(v)
	case float64:
		minutes = v
	default:
		return 0, fmt.Errorf("timeout-minutes: expected a positive whole number, got %v", value)
	}
	if minutes < 1 || minutes != math.Trunc(minutes) {
		return 0, fmt.Errorf("timeout-minutes: expected a positive whole number, got %v", value)
	}
	return int64(minutes), nil
}
