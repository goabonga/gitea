// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"context"

	"gitea.dev/modelmigration/base"
	"gitea.dev/modules/timeutil"

	"xorm.io/xorm"
)

func AddActionRunJobValidation(_ context.Context, x base.EngineMigration) error {
	type ActionRunJob struct {
		IsManualValidation bool `xorm:"NOT NULL DEFAULT FALSE"`
	}
	if _, err := x.SyncWithOptions(xorm.SyncOptions{
		IgnoreConstrains:  true,
		IgnoreDropIndices: true,
	}, new(ActionRunJob)); err != nil {
		return err
	}

	type ActionRunJobValidation struct {
		ID           int64
		RepoID       int64    `xorm:"index"`
		RunID        int64    `xorm:"index"`
		JobID        int64    `xorm:"UNIQUE NOT NULL"`
		Instructions string   `xorm:"TEXT"`
		Approvers    []string `xorm:"JSON TEXT"`
		Decision     int      `xorm:"NOT NULL DEFAULT 0"`
		DeciderID    int64    `xorm:"NOT NULL DEFAULT 0"`
		Comment      string   `xorm:"TEXT"`
		Decided      timeutil.TimeStamp
		Created      timeutil.TimeStamp `xorm:"created"`
	}
	return x.Sync(new(ActionRunJobValidation))
}
