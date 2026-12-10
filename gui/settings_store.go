package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/ayn2op/arikawa/v3/discord"
)

// settingsFileName is the settings file inside the app's config directory.
const settingsFileName = "settings.json"

// savedChannel identifies a channel to reopen; the guild is zero for DMs.
type savedChannel struct {
	GuildID   discord.GuildID   `json:"guild_id"`
	ChannelID discord.ChannelID `json:"channel_id"`
}

// persistedSettings is the on-disk JSON shape of settings.json. Fields are
// additive: unknown or missing keys decode to their zero values, so old and
// new versions of the app can share the file.
type persistedSettings struct {
	NotificationsDisabled bool `json:"notifications_disabled"`
	SidebarsHidden        bool `json:"sidebars_hidden"`

	// LastChannels is keyed by user ID so switching accounts does not try
	// to reopen a channel the other account cannot see.
	LastChannels map[string]savedChannel `json:"last_channels,omitempty"`

	WindowWidth  float32 `json:"window_width,omitempty"`
	WindowHeight float32 `json:"window_height,omitempty"`
}

// settingsStore holds the persisted UI settings and writes them back on
// every change. It is safe for concurrent use.
type settingsStore struct {
	// path is where Save writes; empty keeps the settings in memory only.
	path string

	mutex    sync.Mutex
	settings persistedSettings

	// saveMutex serializes writes so concurrent background saves cannot
	// interleave their temp-file renames out of order.
	saveMutex sync.Mutex
}

// appSettings is the process-wide settings store. It starts in memory only,
// so code paths running before main loads the file (and tests) never see a
// nil store; main replaces it with the file-backed one.
var appSettings = newSettingsStore("")

// newSettingsStore returns an empty store that saves to path.
func newSettingsStore(path string) *settingsStore {
	return &settingsStore{path: path}
}

// defaultSettingsPath returns os.UserConfigDir()/discord-gui/settings.json.
func defaultSettingsPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(configDir, "discord-gui", settingsFileName), nil
}

// loadSettingsStore reads the settings file at path. A missing file yields
// defaults; a corrupt one also yields defaults plus the error, so a broken
// file never blocks startup and is overwritten by the next save.
func loadSettingsStore(path string) (*settingsStore, error) {
	store := newSettingsStore(path)

	err := store.Load()
	if errors.Is(err, fs.ErrNotExist) {
		return store, nil
	}

	return store, err
}

// Load replaces the in-memory settings with the file's contents.
func (store *settingsStore) Load() error {
	if store.path == "" {
		return nil
	}

	data, err := os.ReadFile(store.path)
	if err != nil {
		return err
	}

	var loaded persistedSettings
	if err := json.Unmarshal(data, &loaded); err != nil {
		return err
	}

	store.mutex.Lock()
	store.settings = loaded
	store.mutex.Unlock()

	return nil
}

// Save writes the settings atomically: a temp file in the same directory is
// synced and renamed over the old one, so a crash mid-write leaves either
// the old or the new file, never a truncated one.
func (store *settingsStore) Save() error {
	if store.path == "" {
		return nil
	}

	store.saveMutex.Lock()
	defer store.saveMutex.Unlock()

	// Marshal under the save lock so the last writer always writes the
	// latest state, whichever goroutine wins the race.
	store.mutex.Lock()
	data, err := json.MarshalIndent(store.settings, "", "  ")
	store.mutex.Unlock()
	if err != nil {
		return err
	}

	return writeFileAtomic(store.path, append(data, '\n'))
}

// saveInBackground persists without blocking the UI thread; settings are
// small and a failed write only loses a preference.
func (store *settingsStore) saveInBackground() {
	go func() { _ = store.Save() }()
}

// update applies change under the lock and schedules a save.
func (store *settingsStore) update(change func(settings *persistedSettings)) {
	store.mutex.Lock()
	change(&store.settings)
	store.mutex.Unlock()

	store.saveInBackground()
}

// NotificationsDisabled reports whether desktop notifications are off.
func (store *settingsStore) NotificationsDisabled() bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return store.settings.NotificationsDisabled
}

// SetNotificationsDisabled stores the /notify toggle.
func (store *settingsStore) SetNotificationsDisabled(disabled bool) {
	store.update(func(settings *persistedSettings) { settings.NotificationsDisabled = disabled })
}

// SidebarsHidden reports whether the sidebars were hidden last time.
func (store *settingsStore) SidebarsHidden() bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return store.settings.SidebarsHidden
}

// SetSidebarsHidden stores the Ctrl+B / /sidebar toggle.
func (store *settingsStore) SetSidebarsHidden(hidden bool) {
	store.update(func(settings *persistedSettings) { settings.SidebarsHidden = hidden })
}

// LastChannel returns the channel userID had open last, if any.
func (store *settingsStore) LastChannel(userID discord.UserID) (savedChannel, bool) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	channel, found := store.settings.LastChannels[userID.String()]

	return channel, found && channel.ChannelID.IsValid()
}

// SetLastChannel remembers the channel userID has open.
func (store *settingsStore) SetLastChannel(userID discord.UserID, guildID discord.GuildID, channelID discord.ChannelID) {
	if !userID.IsValid() || !channelID.IsValid() {
		return
	}

	store.update(func(settings *persistedSettings) {
		if settings.LastChannels == nil {
			settings.LastChannels = map[string]savedChannel{}
		}

		settings.LastChannels[userID.String()] = savedChannel{GuildID: guildID, ChannelID: channelID}
	})
}

// WindowSize returns the saved window content size; ok is false when none
// was saved or it is implausibly small.
func (store *settingsStore) WindowSize() (width, height float32, ok bool) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	width, height = store.settings.WindowWidth, store.settings.WindowHeight

	return width, height, width >= minSavedWindowSide && height >= minSavedWindowSide
}

// minSavedWindowSide rejects degenerate sizes, e.g. saved while minimized.
const minSavedWindowSide = 200

// SetWindowSize stores the window size and saves synchronously, because it
// is called while the app is closing and a background save could be lost.
func (store *settingsStore) SetWindowSize(width, height float32) error {
	store.mutex.Lock()
	store.settings.WindowWidth, store.settings.WindowHeight = width, height
	store.mutex.Unlock()

	return store.Save()
}

// writeFileAtomic writes data to path via a synced temp file and rename,
// with owner-only permissions like the token file.
func writeFileAtomic(path string, data []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}

	tempFile, err := os.CreateTemp(directory, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}

	tempPath := tempFile.Name()
	succeeded := false
	defer func() {
		if !succeeded {
			_ = os.Remove(tempPath)
		}
	}()

	if _, err := tempFile.Write(data); err != nil {
		_ = tempFile.Close()

		return err
	}

	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()

		return err
	}

	if err := tempFile.Close(); err != nil {
		return err
	}

	if err := os.Rename(tempPath, path); err != nil {
		return err
	}

	succeeded = true

	return nil
}
