package main

import (
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/coresvc"
)

func TestStartEmbeddedAndShutdown(t *testing.T) {
	dir := t.TempDir()
	cache := t.TempDir()
	t.Cleanup(func() {
		config.SetRuntimeDirs("", "")
	})
	inst, err := coresvc.StartEmbedded(coresvc.Options{
		DataDir:      dir,
		CacheDir:     cache,
		DisableShell: true,
	})
	if err != nil {
		t.Fatalf("StartEmbedded failed: %v", err)
	}
	if inst.Client() == nil || inst.Addr() == "" || inst.Token() == "" {
		t.Fatalf("expected non-empty client/addr/token")
	}
	inst.Shutdown()
	<-inst.Done()
}
