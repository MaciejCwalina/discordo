package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ayn2op/arikawa/v3/discord"
)

// TestSettingsStoreRoundTrip saves every setting and reads it back from a
// fresh store.
func TestSettingsStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", settingsFileName)

	store, err := loadSettingsStore(path)
	if err != nil {
		t.Fatalf("load missing file: %v", err)
	}

	if store.NotificationsDisabled() || store.SidebarsHidden() {
		t.Fatal("defaults should be enabled notifications and visible sidebars")
	}

	if _, _, ok := store.WindowSize(); ok {
		t.Fatal("no window size should be saved yet")
	}

	userID := discord.UserID(42)
	store.settings.NotificationsDisabled = true
	store.settings.SidebarsHidden = true
	store.settings.LastChannels = map[string]savedChannel{userID.String(): {GuildID: 7, ChannelID: 8}}
	if err := store.SetWindowSize(1200, 800); err != nil {
		t.Fatalf("save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	if info.Mode().Perm() != 0o600 {
		t.Errorf("settings file mode = %v, want 0600", info.Mode().Perm())
	}

	reloaded, err := loadSettingsStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}

	if !reloaded.NotificationsDisabled() || !reloaded.SidebarsHidden() {
		t.Error("toggles not persisted")
	}

	if width, height, ok := reloaded.WindowSize(); !ok || width != 1200 || height != 800 {
		t.Errorf("window size = %v x %v (%v)", width, height, ok)
	}

	channel, found := reloaded.LastChannel(userID)
	if !found || channel.GuildID != 7 || channel.ChannelID != 8 {
		t.Errorf("last channel = %+v, %v", channel, found)
	}

	if _, found := reloaded.LastChannel(discord.UserID(43)); found {
		t.Error("another account must not inherit the last channel")
	}

	// The temp file must not be left behind.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Errorf("config dir holds %d entries, want only settings.json (%v)", len(entries), err)
	}
}

// TestSettingsStoreCorruptFile falls back to defaults on bad JSON.
func TestSettingsStoreCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), settingsFileName)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := loadSettingsStore(path)
	if err == nil {
		t.Fatal("expected a decode error")
	}

	if store == nil || store.SidebarsHidden() {
		t.Fatal("corrupt file should yield a usable default store")
	}
}

// TestSettingsStoreRejectsTinyWindow ignores sizes saved while minimized.
func TestSettingsStoreRejectsTinyWindow(t *testing.T) {
	store := newSettingsStore("")
	if err := store.SetWindowSize(10, 10); err != nil {
		t.Fatal(err)
	}

	if _, _, ok := store.WindowSize(); ok {
		t.Fatal("tiny window size accepted")
	}
}
