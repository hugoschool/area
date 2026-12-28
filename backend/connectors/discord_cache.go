package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	discordAccessCacheMaxEntries    = 4096
	discordMaxConcurrentRemoteCalls = 4
)

var (
	discordAccessCacheTTL       = 30 * time.Second
	discordRemoteValidationGate = make(chan struct{}, discordMaxConcurrentRemoteCalls)
	discordAccessInFlightLimit  = 256
)

type discordChannelCacheKey struct {
	baseURL          string
	tokenFingerprint string
	channelID        string
}

type discordGuildCacheKey struct {
	baseURL          string
	userID           int64
	channelID        string
	tokenFingerprint string
}

type discordChannelCacheEntry struct {
	guildID string
	expires time.Time
}

type discordGuildCacheEntry struct {
	expires time.Time
}

type discordChannelCall struct {
	done    chan struct{}
	guildID string
	err     error
}

type discordGuildCall struct {
	done chan struct{}
	err  error
}

var discordValidationCache = struct {
	mu           sync.Mutex
	channels     map[discordChannelCacheKey]discordChannelCacheEntry
	guilds       map[discordGuildCacheKey]discordGuildCacheEntry
	channelCalls map[discordChannelCacheKey]*discordChannelCall
	guildCalls   map[discordGuildCacheKey]*discordGuildCall
}{
	channels:     make(map[discordChannelCacheKey]discordChannelCacheEntry),
	guilds:       make(map[discordGuildCacheKey]discordGuildCacheEntry),
	channelCalls: make(map[discordChannelCacheKey]*discordChannelCall),
	guildCalls:   make(map[discordGuildCacheKey]*discordGuildCall),
}

func discordAccessCacheTTLValue() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("DISCORD_ACCESS_CACHE_TTL")); raw != "" {
		if ttl, err := time.ParseDuration(raw); err == nil {
			return ttl
		}
	}
	return discordAccessCacheTTL
}

func discordTokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:16])
}

func withDiscordRemoteSlot(ctx context.Context, fn func() error) error {
	select {
	case discordRemoteValidationGate <- struct{}{}:
		defer func() { <-discordRemoteValidationGate }()
		return fn()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func lookupDiscordChannelCache(key discordChannelCacheKey, now time.Time) (string, bool) {
	if discordAccessCacheTTLValue() <= 0 {
		return "", false
	}
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	entry, ok := discordValidationCache.channels[key]
	if !ok || !now.Before(entry.expires) {
		if ok {
			delete(discordValidationCache.channels, key)
		}
		return "", false
	}
	return entry.guildID, true
}

func storeDiscordChannelCache(key discordChannelCacheKey, guildID string, now time.Time) {
	ttl := discordAccessCacheTTLValue()
	if ttl <= 0 {
		return
	}
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	if len(discordValidationCache.channels) >= discordAccessCacheMaxEntries {
		for existing, entry := range discordValidationCache.channels {
			if !now.Before(entry.expires) {
				delete(discordValidationCache.channels, existing)
			}
		}
		if len(discordValidationCache.channels) >= discordAccessCacheMaxEntries {
			discordValidationCache.channels = make(map[discordChannelCacheKey]discordChannelCacheEntry)
		}
	}
	discordValidationCache.channels[key] = discordChannelCacheEntry{
		guildID: guildID,
		expires: now.Add(ttl),
	}
}

func lookupDiscordGuildCache(key discordGuildCacheKey, now time.Time) bool {
	if discordAccessCacheTTLValue() <= 0 {
		return false
	}
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	entry, ok := discordValidationCache.guilds[key]
	if !ok || !now.Before(entry.expires) {
		if ok {
			delete(discordValidationCache.guilds, key)
		}
		return false
	}
	return true
}

func storeDiscordGuildCache(key discordGuildCacheKey, now time.Time) {
	ttl := discordAccessCacheTTLValue()
	if ttl <= 0 {
		return
	}
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	if len(discordValidationCache.guilds) >= discordAccessCacheMaxEntries {
		for existing, entry := range discordValidationCache.guilds {
			if !now.Before(entry.expires) {
				delete(discordValidationCache.guilds, existing)
			}
		}
		if len(discordValidationCache.guilds) >= discordAccessCacheMaxEntries {
			discordValidationCache.guilds = make(map[discordGuildCacheKey]discordGuildCacheEntry)
		}
	}
	discordValidationCache.guilds[key] = discordGuildCacheEntry{expires: now.Add(ttl)}
}

func invalidateDiscordChannelCache() {
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	discordValidationCache.channels = make(map[discordChannelCacheKey]discordChannelCacheEntry)
}

func invalidateDiscordUserCache(userID int64) {
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	for key := range discordValidationCache.guilds {
		if key.userID == userID {
			delete(discordValidationCache.guilds, key)
		}
	}
}

func resetDiscordAccessCache() {
	discordValidationCache.mu.Lock()
	defer discordValidationCache.mu.Unlock()
	discordValidationCache.channels = make(map[discordChannelCacheKey]discordChannelCacheEntry)
	discordValidationCache.guilds = make(map[discordGuildCacheKey]discordGuildCacheEntry)
	discordValidationCache.channelCalls = make(map[discordChannelCacheKey]*discordChannelCall)
	discordValidationCache.guildCalls = make(map[discordGuildCacheKey]*discordGuildCall)
}

func singleflightDiscordChannel(ctx context.Context, key discordChannelCacheKey, fetch func() (string, error)) (guildID string, err error) {
	discordValidationCache.mu.Lock()
	if call, ok := discordValidationCache.channelCalls[key]; ok {
		discordValidationCache.mu.Unlock()
		select {
		case <-call.done:
			return call.guildID, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if discordAccessInFlightLimit > 0 && len(discordValidationCache.channelCalls) >= discordAccessInFlightLimit {
		discordValidationCache.mu.Unlock()
		return "", markDiscordTransient(errors.New("discord: too many concurrent channel lookups"))
	}
	call := &discordChannelCall{done: make(chan struct{})}
	discordValidationCache.channelCalls[key] = call
	discordValidationCache.mu.Unlock()

	defer func() {
		if recovered := recover(); recovered != nil {
			guildID = ""
			err = fmt.Errorf("discord: channel lookup panicked: %v", recovered)
		}
		discordValidationCache.mu.Lock()
		call.guildID = guildID
		call.err = err
		delete(discordValidationCache.channelCalls, key)
		close(call.done)
		discordValidationCache.mu.Unlock()
	}()
	guildID, err = fetch()
	return guildID, err
}

func singleflightDiscordGuild(ctx context.Context, key discordGuildCacheKey, fetch func() error) (err error) {
	discordValidationCache.mu.Lock()
	if call, ok := discordValidationCache.guildCalls[key]; ok {
		discordValidationCache.mu.Unlock()
		select {
		case <-call.done:
			return call.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if discordAccessInFlightLimit > 0 && len(discordValidationCache.guildCalls) >= discordAccessInFlightLimit {
		discordValidationCache.mu.Unlock()
		return markDiscordTransient(errors.New("discord: too many concurrent guild lookups"))
	}
	call := &discordGuildCall{done: make(chan struct{})}
	discordValidationCache.guildCalls[key] = call
	discordValidationCache.mu.Unlock()

	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("discord: guild lookup panicked: %v", recovered)
		}
		discordValidationCache.mu.Lock()
		call.err = err
		delete(discordValidationCache.guildCalls, key)
		close(call.done)
		discordValidationCache.mu.Unlock()
	}()
	err = fetch()
	return err
}
