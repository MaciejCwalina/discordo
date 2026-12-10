package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// imageDiskCacheLimit is the total size the on-disk image cache may
	// grow to before the least recently used files are evicted.
	imageDiskCacheLimit = 200 << 20

	// imageDiskCacheTarget is what eviction trims the cache down to, so a
	// prune is not triggered again by the very next write.
	imageDiskCacheTarget = 160 << 20

	// imageDiskCachePruneEvery is how many bytes may be written between
	// size checks; walking the directory on every write would be wasteful.
	imageDiskCachePruneEvery = 16 << 20
)

// imageDiskCache stores raw downloaded image bytes under the user cache
// directory so images survive restarts instead of refetching every launch.
var imageDiskCache = struct {
	once      sync.Once
	directory string

	mutex             sync.Mutex
	writtenSincePrune int64
	pruneRunning      bool
}{}

// imageDiskCacheDirectory returns the cache directory, creating it on first
// use. It returns "" when no cache directory is available, which turns the
// disk cache off.
func imageDiskCacheDirectory() string {
	imageDiskCache.once.Do(func() {
		base, err := os.UserCacheDir()
		if err != nil {
			log.Printf("image disk cache disabled: %v", err)

			return
		}

		directory := filepath.Join(base, "discord-gui", "images")
		if err := os.MkdirAll(directory, 0o755); err != nil {
			log.Printf("image disk cache disabled: %v", err)

			return
		}

		imageDiskCache.directory = directory

		// Trim whatever earlier runs left behind, off the UI path.
		go pruneImageDiskCache()
	})

	return imageDiskCache.directory
}

// imageCacheKey names the cache file for rawURL. The query string and
// fragment are dropped because Discord CDN links carry expiring signature
// parameters (?ex=&is=&hm=) that change while the file stays the same.
func imageCacheKey(rawURL string) string {
	stable := rawURL

	if parsed, err := url.Parse(rawURL); err == nil {
		parsed.RawQuery = ""
		parsed.ForceQuery = false
		parsed.Fragment = ""
		stable = parsed.String()
	}

	sum := sha256.Sum256([]byte(stable))

	return hex.EncodeToString(sum[:])
}

// readImageDiskCache returns the cached bytes for rawURL, if present. A hit
// bumps the file's modification time so eviction drops cold files first.
func readImageDiskCache(rawURL string) ([]byte, bool) {
	directory := imageDiskCacheDirectory()
	if directory == "" {
		return nil, false
	}

	path := filepath.Join(directory, imageCacheKey(rawURL))

	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}

	now := time.Now()
	_ = os.Chtimes(path, now, now)

	return data, true
}

// writeImageDiskCache stores data for rawURL. It writes to a temporary file
// and renames it so a concurrent reader never sees a partial image.
func writeImageDiskCache(rawURL string, data []byte) {
	directory := imageDiskCacheDirectory()
	if directory == "" || len(data) == 0 {
		return
	}

	temporary, err := os.CreateTemp(directory, ".partial-*")
	if err != nil {
		return
	}

	_, writeErr := temporary.Write(data)
	closeErr := temporary.Close()

	if writeErr != nil || closeErr != nil {
		_ = os.Remove(temporary.Name())

		return
	}

	if err := os.Rename(temporary.Name(), filepath.Join(directory, imageCacheKey(rawURL))); err != nil {
		_ = os.Remove(temporary.Name())

		return
	}

	imageDiskCache.mutex.Lock()
	imageDiskCache.writtenSincePrune += int64(len(data))
	shouldPrune := imageDiskCache.writtenSincePrune >= imageDiskCachePruneEvery
	imageDiskCache.mutex.Unlock()

	if shouldPrune {
		go pruneImageDiskCache()
	}
}

// pruneImageDiskCache deletes the least recently used files once the cache
// exceeds imageDiskCacheLimit, until it fits within imageDiskCacheTarget.
// Only one prune runs at a time.
func pruneImageDiskCache() {
	imageDiskCache.mutex.Lock()
	if imageDiskCache.pruneRunning {
		imageDiskCache.mutex.Unlock()

		return
	}

	imageDiskCache.pruneRunning = true
	imageDiskCache.writtenSincePrune = 0
	imageDiskCache.mutex.Unlock()

	defer func() {
		imageDiskCache.mutex.Lock()
		imageDiskCache.pruneRunning = false
		imageDiskCache.mutex.Unlock()
	}()

	directory := imageDiskCache.directory
	if directory == "" {
		return
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}

	files := make([]cachedImageFile, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		files = append(files, cachedImageFile{name: entry.Name(), size: info.Size(), modified: info.ModTime()})
	}

	for _, name := range imageCacheEvictions(files, imageDiskCacheLimit, imageDiskCacheTarget) {
		_ = os.Remove(filepath.Join(directory, name))
	}
}

// cachedImageFile is one file in the disk cache as seen by eviction.
type cachedImageFile struct {
	name     string
	size     int64
	modified time.Time
}

// imageCacheEvictions returns the names to delete, oldest first, so the
// remaining total fits within target. Nothing is evicted while the total
// stays within limit.
func imageCacheEvictions(files []cachedImageFile, limit int64, target int64) []string {
	var total int64
	for _, file := range files {
		total += file.size
	}

	if total <= limit {
		return nil
	}

	sorted := append([]cachedImageFile(nil), files...)
	sort.Slice(sorted, func(left, right int) bool {
		return sorted[left].modified.Before(sorted[right].modified)
	})

	var evicted []string
	for _, file := range sorted {
		if total <= target {
			break
		}

		evicted = append(evicted, file.name)
		total -= file.size
	}

	return evicted
}
