// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"context"

	"gitea.dev/modelmigration/base"

	"xorm.io/xorm"
)

func AddTemplatesToActionRunJobValidation(_ context.Context, x base.EngineMigration) error {
	type ActionRunJobValidation struct {
		IssueTitle    string            `xorm:"TEXT"`
		IssueBody     string            `xorm:"TEXT"`
		Messages      map[string]string `xorm:"JSON TEXT"`
		CloseComments map[string]string `xorm:"JSON TEXT"`
	}
	_, err := x.SyncWithOptions(xorm.SyncOptions{
		IgnoreConstrains:  true,
		IgnoreDropIndices: true,
	}, new(ActionRunJobValidation))
	return err
}
