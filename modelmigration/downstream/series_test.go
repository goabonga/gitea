// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"testing"

	"gitea.dev/modelmigration/migrationtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrateGiteaDatabase(t *testing.T) {
	type ActionRunJob struct {
		ID    int64
		RunID int64 `xorm:"index"`
	}
	x, deferrable := migrationtest.PrepareTestEnv(t, 0, new(ActionRunJob))
	defer deferrable()
	if x == nil || t.Failed() {
		return
	}

	require.NoError(t, Migrate(t.Context(), x, false))
	require.NoError(t, EnsureUpToDate(x))

	tables := migrationtest.LoadTableSchemasMap(t, x)
	require.Contains(t, tables, "action_run_job")
	assert.NotNil(t, tables["action_run_job"].GetColumn("is_manual_validation"))
	require.Contains(t, tables, "action_run_job_validation")
	for _, column := range []string{"approvers", "deadline", "issue_id", "messages", "job_messages"} {
		assert.NotNil(t, tables["action_run_job_validation"].GetColumn(column), column)
	}
}
