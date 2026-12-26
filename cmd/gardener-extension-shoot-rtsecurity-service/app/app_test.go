// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/cmd"
	"github.com/k8sstormcenter/gardener-extension-shoot-rtsecurity-service/pkg/controller/lifecycle"
)

func completedTestExtensionOptions(t *testing.T) *cmd.ExtensionOptions {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	const content = "apiVersion: rtsecurity.extensions.config.gardener.cloud/v1alpha1\nkind: Configuration\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("failed writing temp config: %v", err)
	}
	opts := &cmd.ExtensionOptions{ConfigLocation: cfgPath}
	if err := opts.Complete(); err != nil {
		t.Fatalf("extensionCtrlOpts.Complete() failed: %v", err)
	}
	return opts
}

func TestApplyLifecycleOptionsSetsIgnoreOperationAnnotation(t *testing.T) {
	extensionCtrlOpts := completedTestExtensionOptions(t)

	reconcileOpts := defaultReconcilerOptions()
	if err := reconcileOpts.Complete(); err != nil {
		t.Fatalf("reconcileOpts.Complete() failed: %v", err)
	}

	var opts lifecycle.AddOptions
	applyLifecycleOptions(extensionCtrlOpts, reconcileOpts, &opts)

	if !opts.IgnoreOperationAnnotation {
		t.Fatalf("expected IgnoreOperationAnnotation to be true, got false")
	}
}

func TestApplyLifecycleOptionsRespectsFalseOverride(t *testing.T) {
	extensionCtrlOpts := completedTestExtensionOptions(t)

	reconcileOpts := defaultReconcilerOptions()
	reconcileOpts.IgnoreOperationAnnotation = false
	if err := reconcileOpts.Complete(); err != nil {
		t.Fatalf("reconcileOpts.Complete() failed: %v", err)
	}

	opts := lifecycle.AddOptions{IgnoreOperationAnnotation: true}
	applyLifecycleOptions(extensionCtrlOpts, reconcileOpts, &opts)

	if opts.IgnoreOperationAnnotation {
		t.Fatalf("expected IgnoreOperationAnnotation to be false, got true")
	}
}
