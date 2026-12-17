// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"context"

	"gitea.dev/modelmigration/base"

	"xorm.io/xorm"
)

func AddIssueToActionRunJobValidation(_ context.Context, x base.EngineMigration) error {
	type ActionRunJobValidation struct {
		CreateIssue bool  `xorm:"NOT NULL DEFAULT FALSE"`
		IssueID     int64 `xorm:"index NOT NULL DEFAULT 0"`
	}
	_, err := x.SyncWithOptions(xorm.SyncOptions{
		IgnoreConstrains:  true,
		IgnoreDropIndices: true,
	}, new(ActionRunJobValidation))
	return err
}
