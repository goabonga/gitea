// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package downstream

import (
	"context"
	"errors"
	"testing"

	"gitea.dev/modelmigration/base"
	"gitea.dev/modelmigration/migrationtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrate(t *testing.T) {
	x, deferrable := migrationtest.PrepareTestEnv(t, 0)
	defer deferrable()
	if x == nil || t.Failed() {
		return
	}

	var ran []string
	record := func(name string) *migration {
		return newMigration(name, func(context.Context, base.EngineMigration) error {
			ran = append(ran, name)
			return nil
		})
	}
	version := func(t *testing.T) int64 {
		v := &Version{ID: 1}
		has, err := x.Get(v)
		require.NoError(t, err)
		require.True(t, has)
		return v.Version
	}
	reset := func(t *testing.T) {
		require.NoError(t, x.DropTables(new(Version)))
		ran = nil
	}

	t.Run("fresh install", func(t *testing.T) {
		reset(t)
		require.NoError(t, migrate(t.Context(), x, true, []*migration{record("a"), record("b")}))
		assert.Empty(t, ran)
		assert.EqualValues(t, 2, version(t))
		require.NoError(t, ensureUpToDate(x, 2))
	})

	t.Run("upstream database", func(t *testing.T) {
		reset(t)
		require.Error(t, ensureUpToDate(x, 0))
		require.NoError(t, migrate(t.Context(), x, false, []*migration{record("a"), record("b")}))
		assert.Equal(t, []string{"a", "b"}, ran)
		assert.EqualValues(t, 2, version(t))

		ran = nil
		require.NoError(t, migrate(t.Context(), x, false, []*migration{record("a"), record("b"), record("c")}))
		assert.Equal(t, []string{"c"}, ran)
		assert.EqualValues(t, 3, version(t))
		require.Error(t, ensureUpToDate(x, 4))
	})

	t.Run("failed migration", func(t *testing.T) {
		reset(t)
		fail := newMigration("fail", func(context.Context, base.EngineMigration) error { return errors.New("boom") })
		require.ErrorContains(t, migrate(t.Context(), x, false, []*migration{record("a"), fail, record("c")}), "downstream migration[2]: fail failed: boom")
		assert.Equal(t, []string{"a"}, ran)
		assert.EqualValues(t, 1, version(t))
	})

	t.Run("newer database", func(t *testing.T) {
		reset(t)
		require.NoError(t, migrate(t.Context(), x, false, []*migration{record("a"), record("b")}))
		ran = nil
		require.ErrorContains(t, migrate(t.Context(), x, false, []*migration{record("a")}), "is for a newer build")
		assert.Empty(t, ran)
		assert.EqualValues(t, 2, version(t))
	})
}
