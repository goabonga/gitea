// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

// Package downstream holds the database migrations of this distribution.
//
// They form a series apart from the Gitea ones, with its own version in the
// downstream_version table, so that the Gitea series keeps the numbering of
// upstream Gitea and can be caught up with at any time. They run after the
// Gitea migrations.
package downstream

import (
	"context"
	"errors"
	"fmt"

	"gitea.dev/modelmigration/base"
	"gitea.dev/modules/log"

	"xorm.io/xorm/names"
)

// Version is the number of downstream migrations applied to the database.
type Version struct {
	ID      int64 `xorm:"pk autoincr"`
	Version int64
}

// TableName keeps the version apart from the Gitea one.
func (Version) TableName() string {
	return "downstream_version"
}

type migration struct {
	description string
	migrate     func(context.Context, base.EngineMigration) error
}

func newMigration(desc string, fn func(context.Context, base.EngineMigration) error) *migration {
	return &migration{description: desc, migrate: fn}
}

// prepareMigrationTasks lists the downstream migrations. A migration is numbered
// by its position, from 1: only append to the list, never remove or reorder.
func prepareMigrationTasks() []*migration {
	return []*migration{
		newMigration("Add manual validation of Actions jobs", AddActionRunJobValidation),
		newMigration("Add timeout to manual validation of Actions jobs", AddTimeoutToActionRunJobValidation),
		newMigration("Add issue to manual validation of Actions jobs", AddIssueToActionRunJobValidation),
		newMigration("Add templates to manual validation of Actions jobs", AddTemplatesToActionRunJobValidation),
		newMigration("Add job messages to manual validation of Actions jobs", AddJobMessagesToActionRunJobValidation),
	}
}

// ExpectedVersion returns the downstream version of an up to date database.
func ExpectedVersion() int64 {
	return int64(len(prepareMigrationTasks()))
}

// Migrate runs the pending downstream migrations. freshInstall tells that the
// database has just been created, with every table already current.
func Migrate(ctx context.Context, x base.EngineMigration, freshInstall bool) error {
	return migrate(ctx, x, freshInstall, prepareMigrationTasks())
}

func migrate(ctx context.Context, x base.EngineMigration, freshInstall bool, migrations []*migration) error {
	x.SetMapper(names.GonicMapper{})
	if err := x.Sync(new(Version)); err != nil {
		return fmt.Errorf("sync: %w", err)
	}

	expected := int64(len(migrations))
	current := &Version{ID: 1}
	has, err := x.Get(current)
	if err != nil {
		return fmt.Errorf("get: %w", err)
	}
	if !has {
		// a database of upstream Gitea has none of the downstream migrations yet
		current.ID = 0
		current.Version = 0
		if freshInstall {
			current.Version = expected
		}
		if _, err = x.Insert(current); err != nil {
			return fmt.Errorf("insert: %w", err)
		}
	}

	if current.Version > expected {
		return fmt.Errorf("database downstream migration version %d is for a newer build (%d), use the matching build", current.Version, expected)
	}

	for i := current.Version; i < expected; i++ {
		m := migrations[i]
		log.Info("Downstream migration[%d]: %s", i+1, m.description)
		// Reset the mapper between each migration - migrations are not supposed to depend on each other
		x.SetMapper(names.GonicMapper{})
		if err = m.migrate(ctx, x); err != nil {
			return fmt.Errorf("downstream migration[%d]: %s failed: %w", i+1, m.description, err)
		}
		current.Version = i + 1
		if _, err = x.ID(current.ID).Cols("version").Update(current); err != nil {
			return err
		}
	}
	return nil
}

// EnsureUpToDate checks that every downstream migration has been applied.
func EnsureUpToDate(x base.EngineMigration) error {
	return ensureUpToDate(x, ExpectedVersion())
}

func ensureUpToDate(x base.EngineMigration, expected int64) error {
	current := &Version{ID: 1}
	has, err := x.Get(current)
	if err != nil {
		return err
	}
	if !has {
		return errors.New("database has no downstream migration version")
	}
	if current.Version != expected {
		return fmt.Errorf(`current database downstream migration version %d is not equal to the expected version %d. Please run "gitea [--config /path/to/app.ini] migrate" to update the database version`, current.Version, expected)
	}
	return nil
}
