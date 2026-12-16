package agentapi

import "time"

const (
	PathCacheReserve = "/agent/v1/cache/reserve"
	PathCacheUpload  = "/agent/v1/cache/upload"
	PathCacheCommit  = "/agent/v1/cache/commit"
	PathCacheAbort   = "/agent/v1/cache/abort"
	PathCacheLookup  = "/agent/v1/cache/lookup"

	CodeCacheExists   = "cache_exists"
	CodeCacheDenied   = "cache_denied"
	CodeCacheTooLarge = "cache_too_large"
	CodeCacheStale    = "cache_stale"
	CodeCacheBadKey   = "cache_bad_key"

	MaxCacheKeyLen      = 512
	MaxCacheRestoreKeys = 10
)

type CacheReserve struct {
	Key     string `json:"key"`
	Version string `json:"version"`
}

type CacheReservation struct {
	ID       string `json:"id"`
	MaxBytes int64  `json:"maxBytes"`
}

type CacheUpload struct {
	Key         string `json:"key"`
	Version     string `json:"version"`
	Reservation string `json:"reservation"`
	Size        int64  `json:"size"`
}

type CachePart struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Offset  int64             `json:"offset"`
	Size    int64             `json:"size"`
}

type CacheUploadPlan struct {
	Parts   []CachePart `json:"parts"`
	Expires time.Time   `json:"expires"`
}

type CacheCommit struct {
	Key         string   `json:"key"`
	Version     string   `json:"version"`
	Reservation string   `json:"reservation"`
	ETags       []string `json:"etags,omitempty"`
}

type CacheCommitted struct {
	EntryID string `json:"entryId"`
}

type CacheLookup struct {
	Key         string   `json:"key"`
	RestoreKeys []string `json:"restoreKeys,omitempty"`
	Version     string   `json:"version"`
}

type CacheEntry struct {
	Found   bool      `json:"found"`
	Key     string    `json:"key,omitempty"`
	EntryID string    `json:"entryId,omitempty"`
	Size    int64     `json:"size,omitempty"`
	URL     string    `json:"url,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
}
