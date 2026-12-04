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

package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/devops-thiago/opsllama/internal/clients"
	"github.com/devops-thiago/opsllama/internal/config"
)

func writeMinimalKubeconfig(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "config")
	content := `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://127.0.0.1:6443
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
users:
- name: test
  user:
    token: fake-token
`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestConnectKubernetes_InCluster(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)

	t.Run("outside cluster falls back to default kubeconfig", func(t *testing.T) {
		orig := newInClusterKubeClients
		t.Cleanup(func() { newInClusterKubeClients = orig })
		newInClusterKubeClients = func() (*clients.KubeClients, error) {
			return nil, fmt.Errorf("in-cluster config: %w", rest.ErrNotInCluster)
		}

		home := t.TempDir()
		kubeDir := filepath.Join(home, ".kube")
		require.NoError(t, os.MkdirAll(kubeDir, 0o700))
		writeMinimalKubeconfig(t, kubeDir)
		t.Setenv("HOME", home)

		clusters, awsClients, err := connectKubernetes(context.Background(), &config.Config{}, logger)
		require.NoError(t, err)
		require.Nil(t, awsClients)
		require.Contains(t, clusters, "")
		require.NotNil(t, clusters[""])
	})

	t.Run("inside cluster connects without kubeconfig", func(t *testing.T) {
		orig := newInClusterKubeClients
		t.Cleanup(func() { newInClusterKubeClients = orig })
		sentinel := &clients.KubeClients{}
		called := false
		newInClusterKubeClients = func() (*clients.KubeClients, error) {
			called = true
			return sentinel, nil
		}

		home := t.TempDir() // deliberately has no .kube/config
		t.Setenv("HOME", home)

		clusters, awsClients, err := connectKubernetes(context.Background(), &config.Config{}, logger)
		require.NoError(t, err)
		require.True(t, called)
		require.Nil(t, awsClients)
		require.Same(t, sentinel, clusters[""])
	})

	t.Run("inside cluster broken service account error fails directly", func(t *testing.T) {
		orig := newInClusterKubeClients
		t.Cleanup(func() { newInClusterKubeClients = orig })
		newInClusterKubeClients = func() (*clients.KubeClients, error) {
			return nil, errors.New("permission denied reading serviceaccount token")
		}

		_, _, err := connectKubernetes(context.Background(), &config.Config{}, logger)
		require.ErrorContains(t, err, "kubernetes (in-cluster):")
		require.ErrorContains(t, err, "permission denied reading serviceaccount token")
	})

	t.Run("explicit kubeconfig skips in-cluster detection", func(t *testing.T) {
		orig := newInClusterKubeClients
		t.Cleanup(func() { newInClusterKubeClients = orig })
		newInClusterKubeClients = func() (*clients.KubeClients, error) {
			t.Fatal("in-cluster auto-detection must not run when --kubeconfig is explicitly set")
			return nil, nil
		}

		kcPath := writeMinimalKubeconfig(t, t.TempDir())
		clusters, awsClients, err := connectKubernetes(context.Background(), &config.Config{Kubeconfig: kcPath}, logger)
		require.NoError(t, err)
		require.Nil(t, awsClients)
		require.NotNil(t, clusters[""])
	})
}
