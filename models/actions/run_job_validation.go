// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package actions

import (
	"context"
	"strings"

	"gitea.dev/models/db"
	"gitea.dev/models/organization"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/container"
	"gitea.dev/modules/timeutil"
	"gitea.dev/modules/util"

	"xorm.io/builder"
)

// ValidationDecision is the outcome of a manual validation job.
type ValidationDecision int

const (
	ValidationPending  ValidationDecision = iota // waiting for a user
	ValidationApproved                           // the job succeeded
	ValidationRejected                           // the job failed
)

func (d ValidationDecision) String() string {
	switch d {
	case ValidationApproved:
		return "approved"
	case ValidationRejected:
		return "rejected"
	default:
		return "pending"
	}
}

// ActionRunJobValidation is the request of a manual validation job, created when the job starts.
type ActionRunJobValidation struct {
	ID           int64
	RepoID       int64              `xorm:"index"`
	RunID        int64              `xorm:"index"`
	JobID        int64              `xorm:"UNIQUE NOT NULL"` // ActionRunJob.ID, each attempt has its own job and validation
	Instructions string             `xorm:"TEXT"`
	Approvers    []string           `xorm:"JSON TEXT"` // user names and "org/team" names, anyone with Actions write access when empty
	Decision     ValidationDecision `xorm:"NOT NULL DEFAULT 0"`
	DeciderID    int64              `xorm:"NOT NULL DEFAULT 0"`       // 0 once decided when the validation expired
	Deadline     timeutil.TimeStamp `xorm:"index NOT NULL DEFAULT 0"` // 0 waits forever
	// ResumeOnTimeout approves the validation when it expires, it is rejected otherwise
	ResumeOnTimeout bool `xorm:"NOT NULL DEFAULT FALSE"`
	CreateIssue     bool `xorm:"NOT NULL DEFAULT FALSE"`
	// IssueID is the issue opened for the approvers once the job is running, 0 until then or without one
	IssueID int64 `xorm:"index NOT NULL DEFAULT 0"`
	// IssueTitle, IssueBody, Messages and CloseComments are the templates of the workflow, empty for the default texts
	IssueTitle    string            `xorm:"TEXT"`
	IssueBody     string            `xorm:"TEXT"`
	Messages      map[string]string `xorm:"JSON TEXT"` // by validation state
	JobMessages   map[string]string `xorm:"JSON TEXT"` // by validation state, for the job view
	CloseComments map[string]string `xorm:"JSON TEXT"` // by validation state
	Comment       string            `xorm:"TEXT"`
	Decided       timeutil.TimeStamp
	Created       timeutil.TimeStamp `xorm:"created"`
}

func init() {
	db.RegisterModel(new(ActionRunJobValidation))
}

// LoadApproverUsers resolves the approvers to users, an approver that no longer exists is left out.
func (v *ActionRunJobValidation) LoadApproverUsers(ctx context.Context) ([]*user_model.User, error) {
	users := make([]*user_model.User, 0, len(v.Approvers))
	seen := make(container.Set[int64])
	for _, approver := range v.Approvers {
		members, err := loadApproverMembers(ctx, approver)
		if err != nil {
			return nil, err
		}
		for _, u := range members {
			if seen.Add(u.ID) {
				users = append(users, u)
			}
		}
	}
	return users, nil
}

// loadApproverMembers returns the user named by approver, or the members of the team named "org/team".
func loadApproverMembers(ctx context.Context, approver string) ([]*user_model.User, error) {
	orgName, teamName, isTeam := strings.Cut(approver, "/")
	if !isTeam {
		u, err := user_model.GetUserByName(ctx, approver)
		if user_model.IsErrUserNotExist(err) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		return []*user_model.User{u}, nil
	}
	org, err := user_model.GetUserByName(ctx, orgName)
	if user_model.IsErrUserNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	team, err := organization.GetTeam(ctx, org.ID, teamName)
	if organization.IsErrTeamNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return organization.GetTeamMembers(ctx, &organization.SearchMembersOptions{TeamID: team.ID})
}

// GetRunJobValidation returns the validation of a manual validation job.
func GetRunJobValidation(ctx context.Context, repoID, jobID int64) (*ActionRunJobValidation, error) {
	var v ActionRunJobValidation
	has, err := db.GetEngine(ctx).Where(builder.Eq{"repo_id": repoID, "job_id": jobID}).Get(&v)
	if err != nil {
		return nil, err
	} else if !has {
		return nil, util.NewNotExistErrorf("validation of job %d does not exist", jobID)
	}
	return &v, nil
}

// GetRunJobValidationByIssueID returns the validation an issue was opened for.
func GetRunJobValidationByIssueID(ctx context.Context, repoID, issueID int64) (*ActionRunJobValidation, error) {
	var v ActionRunJobValidation
	has, err := db.GetEngine(ctx).Where(builder.Eq{"repo_id": repoID, "issue_id": issueID}).Get(&v)
	if err != nil {
		return nil, err
	} else if !has {
		return nil, util.NewNotExistErrorf("no validation was opened by issue %d", issueID)
	}
	return &v, nil
}

// GetEffectiveRunJobValidation returns the validation of a manual validation job,
// or of the latest earlier attempt of the same job when a rerun passed its result through.
func GetEffectiveRunJobValidation(ctx context.Context, job *ActionRunJob) (*ActionRunJobValidation, error) {
	var cond builder.Cond = builder.Eq{"repo_id": job.RepoID, "job_id": job.ID}
	if job.AttemptJobID > 0 { // a legacy job predates attempts, so it has no earlier attempt
		cond = builder.Eq{"repo_id": job.RepoID, "run_id": job.RunID}.And(builder.In("job_id", builder.Select("id").From("action_run_job").
			Where(builder.Eq{"run_id": job.RunID, "attempt_job_id": job.AttemptJobID}.And(builder.Lte{"id": job.ID}))))
	}
	var v ActionRunJobValidation
	has, err := db.GetEngine(ctx).Where(cond).Desc("job_id").Get(&v)
	if err != nil {
		return nil, err
	} else if !has {
		return nil, util.NewNotExistErrorf("validation of job %d does not exist", job.ID)
	}
	return &v, nil
}

// FindExpiredRunJobValidations returns the pending validations of running jobs whose deadline has passed.
// A cancelled job keeps its validation pending, it must not be returned again on every call.
func FindExpiredRunJobValidations(ctx context.Context, now timeutil.TimeStamp) ([]*ActionRunJobValidation, error) {
	var validations []*ActionRunJobValidation
	return validations, db.GetEngine(ctx).Where(builder.Eq{"decision": ValidationPending}.
		And(builder.Gt{"deadline": 0}).And(builder.Lte{"deadline": now}).
		And(builder.In("job_id", builder.Select("id").From("action_run_job").Where(builder.Eq{"status": StatusRunning})))).
		Asc("id").Find(&validations)
}

// UpdateRunJobValidationIssue records the issue opened for a validation.
func UpdateRunJobValidationIssue(ctx context.Context, v *ActionRunJobValidation) error {
	_, err := db.GetEngine(ctx).ID(v.ID).Cols("issue_id").Update(v)
	return err
}

// DecideRunJobValidation records a decision on a pending validation, it reports false when the validation was already decided.
func DecideRunJobValidation(ctx context.Context, v *ActionRunJobValidation) (bool, error) {
	n, err := db.GetEngine(ctx).Where(builder.Eq{"id": v.ID, "decision": ValidationPending}).
		Cols("decision", "decider_id", "comment", "decided").Update(v)
	return n == 1, err
}
