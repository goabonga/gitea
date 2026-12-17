// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"context"

	"gitea.dev/modelmigration/base"
	"gitea.dev/modules/timeutil"

	"xorm.io/xorm"
)

func AddTimeoutToActionRunJobValidation(_ context.Context, x base.EngineMigration) error {
	type ActionRunJobValidation struct {
		Deadline        timeutil.TimeStamp `xorm:"index NOT NULL DEFAULT 0"`
		ResumeOnTimeout bool               `xorm:"NOT NULL DEFAULT FALSE"`
	}
	_, err := x.SyncWithOptions(xorm.SyncOptions{
		IgnoreConstrains:  true,
		IgnoreDropIndices: true,
	}, new(ActionRunJobValidation))
	return err
}
