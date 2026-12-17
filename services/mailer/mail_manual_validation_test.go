// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package mailer

import (
	"testing"

	actions_model "gitea.dev/models/actions"
	"gitea.dev/models/db"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/test"
	"gitea.dev/modules/translation"
	sender_service "gitea.dev/services/mailer/sender"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMailManualValidationRequest(t *testing.T) {
	defer test.MockVariableValue(&setting.Langs, []string{"en-US"})()
	defer test.MockVariableValue(&setting.Names, []string{"English"})()
	translation.InitLocales(t.Context())
	require.NoError(t, unittest.PrepareTestDatabase())
	defer test.MockVariableValue(&setting.MailService, &setting.Mailer{FromEmail: "gitea@localhost"})()
	defer test.MockVariableValue(&setting.AppURL, "http://localhost:3000/")()
	var messages []*sender_service.Message
	defer test.MockVariableValue(&SendAsync, func(sent ...*sender_service.Message) {
		messages = append(messages, sent...)
	})()

	repo := unittest.AssertExistsAndLoadBean(t, &repo_model.Repository{ID: 1})
	run := &actions_model.ActionRun{Title: "Release 1.2.3", RepoID: repo.ID, OwnerID: repo.OwnerID, Index: 9001, TriggerUserID: 2, Status: actions_model.StatusRunning}
	require.NoError(t, db.Insert(t.Context(), run))
	job := &actions_model.ActionRunJob{RunID: run.ID, RepoID: repo.ID, OwnerID: repo.OwnerID, Name: "Approve deployment", JobID: "validate", IsManualValidation: true, Status: actions_model.StatusRunning}
	require.NoError(t, db.Insert(t.Context(), job))
	// user4 is in org3/team1 too but cannot write to Actions in user2/repo1
	require.NoError(t, db.Insert(t.Context(), &actions_model.ActionRunJobValidation{
		RepoID: repo.ID, RunID: run.ID, JobID: job.ID, Instructions: "Check staging first", Approvers: []string{"user2", "user4", "org3/team1"},
	}))

	require.NoError(t, MailManualValidationRequest(t.Context(), repo, job))
	require.Len(t, messages, 1)
	assert.Equal(t, "User Two <user2@example.com>", messages[0].To)
	assert.Equal(t, "[user2/repo1] Validation requested: Approve deployment", messages[0].Subject)
	assert.Contains(t, messages[0].Body, `<a href='http://localhost:3000/user2/repo1/actions/runs/`)
	assert.Contains(t, messages[0].Body, "Check staging first")
	assert.Contains(t, messages[0].Body, "Release 1.2.3")
}
