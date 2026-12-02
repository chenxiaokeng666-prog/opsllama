// Copyright 2026 Thiago Gonzaga
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !windows

package audit_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/devops-thiago/opsllama/internal/audit"
)

func TestWriter_RejectsNamedPipe(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "audit.fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	_, err := audit.NewWriter(fifo)
	require.Error(t, err)
}

func TestWriter_ErrorIncludesPath(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "audit.fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	_, err := audit.NewWriter(fifo)
	require.Error(t, err)
	require.Contains(t, err.Error(), fifo)
}

func TestWriter_RejectsInsecurePermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604} {
		path := filepath.Join(t.TempDir(), "audit.jsonl")
		require.NoError(t, os.WriteFile(path, nil, mode))
		// Ensure umask didn't mask the loose permission bits.
		require.NoError(t, os.Chmod(path, mode))

		_, err := audit.NewWriter(path)
		require.Error(t, err)
		require.Contains(t, err.Error(), "insecure permissions")
		require.Contains(t, err.Error(), path)
	}
}

func TestWriter_Accepts0600AndCreates0600(t *testing.T) {
	// Pre-existing 0600 file succeeds.
	existing := filepath.Join(t.TempDir(), "existing.jsonl")
	require.NoError(t, os.WriteFile(existing, nil, 0o600))
	w, err := audit.NewWriter(existing)
	require.NoError(t, err)
	require.NoError(t, w.Close())

	// Newly created file gets 0600.
	created := filepath.Join(t.TempDir(), "created.jsonl")
	w2, err := audit.NewWriter(created)
	require.NoError(t, err)
	require.NoError(t, w2.Close())

	fi, err := os.Stat(created)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
}
