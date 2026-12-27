package connectors

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"github.com/hugoschool/area/backend/workflow"
)

func resetDiscordCacheForTest(t *testing.T) {
	t.Helper()
	resetDiscordAccessCache()
	t.Cleanup(resetDiscordAccessCache)
}

func TestDiscordChannelCacheReuseExpiryAndInvalidation(t *testing.T) {
	resetDiscordCacheForTest(t)
	var requests atomic.Int32
	var unauthorized atomic.Bool
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/channels/") {
			requests.Add(1)
			time.Sleep(20 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			if unauthorized.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"message":"401: Unauthorized"}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":"%s","type":0,"guild_id":"900","name":"general"}`, strings.TrimPrefix(r.URL.Path, "/channels/"))
			return
		}
		http.NotFound(w, r)
	}))
	client, _, baseURL, err := discordBotRESTDetails()
	if err != nil {
		t.Fatalf("bot REST details: %v", err)
	}

	// Concurrent lookups for the same channel are collapsed by singleflight and cached.
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "1m")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			guildID, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123")
			if err != nil {
				errs <- err
				return
			}
			if guildID != "900" {
				errs <- fmt.Errorf("guildID = %q", guildID)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent channel lookup: %v", err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("expected one remote channel lookup after singleflight/cache, got %d", requests.Load())
	}
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123"); err != nil {
		t.Fatalf("cached channel lookup: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected cache hit, got %d requests", requests.Load())
	}

	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "20ms")
	resetDiscordAccessCache()
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123"); err != nil {
		t.Fatalf("prime short cache: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123"); err != nil {
		t.Fatalf("expired cache lookup: %v", err)
	}
	if requests.Load() != 3 {
		t.Fatalf("expected cache expiry to refetch, got %d requests", requests.Load())
	}
	invalidateDiscordChannelCache()
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123"); err != nil {
		t.Fatalf("invalidated cache lookup: %v", err)
	}
	if requests.Load() != 4 {
		t.Fatalf("expected explicit invalidation to refetch, got %d requests", requests.Load())
	}
	// A changed bot token fingerprint misses the channel cache.
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "other-bot-secret", 123, "123"); err != nil {
		t.Fatalf("token-changed channel lookup: %v", err)
	}
	if requests.Load() != 5 {
		t.Fatalf("expected bot token fingerprint cache miss, got %d requests", requests.Load())
	}
	// 401 from the channel endpoint clears cached channel metadata.
	unauthorized.Store(true)
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "456"); err == nil ||
		!strings.Contains(err.Error(), "bot token was rejected") {
		t.Fatalf("expected bot token rejection, got %v", err)
	}
	unauthorized.Store(false)
	if _, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", 123, "123"); err != nil {
		t.Fatalf("channel lookup after 401 invalidation: %v", err)
	}
	if requests.Load() != 7 {
		t.Fatalf("expected 401 invalidation to refetch channel metadata, got %d requests", requests.Load())
	}
}

func TestDiscordGuildCacheReuseAndInvalidation(t *testing.T) {
	resetDiscordCacheForTest(t)
	var requests atomic.Int32
	var unauthorized, forbidden atomic.Bool
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/@me/guilds" {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		if unauthorized.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"message":"401: Unauthorized"}`)
			return
		}
		if forbidden.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"message":"403: Forbidden"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[{"id":"900","name":"Guild"}]`)
	}))
	client, _, baseURL, err := discordBotRESTDetails()
	if err != nil {
		t.Fatalf("bot REST details: %v", err)
	}
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "1m")

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-a")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent guild check: %v", err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("expected one remote guild lookup, got %d", requests.Load())
	}
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-a"); err != nil {
		t.Fatalf("cached guild check: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected guild cache hit, got %d requests", requests.Load())
	}

	// A changed token fingerprint misses the cache.
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-b"); err != nil {
		t.Fatalf("token-changed guild check: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("expected token fingerprint cache miss, got %d requests", requests.Load())
	}
	// Explicit invalidation (as performed after token refresh) clears user entries.
	invalidateDiscordUserCache(7)
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-b"); err != nil {
		t.Fatalf("post-invalidation guild check: %v", err)
	}
	if requests.Load() != 3 {
		t.Fatalf("expected invalidation to refetch guilds, got %d requests", requests.Load())
	}

	// 401 invalidates all cached guild membership entries for the user.
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 8, "123", "900", "token-a"); err != nil {
		t.Fatalf("prime user 8 cache: %v", err)
	}
	unauthorized.Store(true)
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 8, "999", "900", "token-a"); err == nil ||
		!strings.Contains(err.Error(), "relink Discord") {
		t.Fatalf("expected authorization error, got %v", err)
	}
	discordValidationCache.mu.Lock()
	remaining := 0
	for key := range discordValidationCache.guilds {
		if key.userID == 8 {
			remaining++
		}
	}
	discordValidationCache.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 401 to invalidate user 8 guild cache, %d entries remain", remaining)
	}

	// 403 invalidates the user's guild membership cache as well.
	unauthorized.Store(false)
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 9, "123", "900", "token-a"); err != nil {
		t.Fatalf("prime user 9 cache: %v", err)
	}
	forbidden.Store(true)
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 9, "999", "900", "token-a"); err == nil ||
		!strings.Contains(err.Error(), "guilds scope") {
		t.Fatalf("expected guilds scope error, got %v", err)
	}
	discordValidationCache.mu.Lock()
	remaining = 0
	for key := range discordValidationCache.guilds {
		if key.userID == 9 {
			remaining++
		}
	}
	discordValidationCache.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 403 to invalidate user 9 guild cache, %d entries remain", remaining)
	}
}

func TestDiscordRemoteValidationConcurrencyIsBounded(t *testing.T) {
	resetDiscordCacheForTest(t)
	var active, maxActive atomic.Int32
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := active.Add(1)
		for {
			peak := maxActive.Load()
			if current <= peak || maxActive.CompareAndSwap(peak, current) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		active.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"%s","type":0,"guild_id":"900","name":"general"}`, strings.TrimPrefix(r.URL.Path, "/channels/"))
	}))
	client, _, baseURL, err := discordBotRESTDetails()
	if err != nil {
		t.Fatalf("bot REST details: %v", err)
	}
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "1m")

	const total = 12
	var wg sync.WaitGroup
	errs := make(chan error, total)
	for i := 0; i < total; i++ {
		id := strconv.Itoa(1000 + i)
		channelID, _, parseErr := parseDiscordSnowflakeString(id)
		if parseErr != nil {
			t.Fatalf("parse test snowflake: %v", parseErr)
		}
		wg.Add(1)
		go func(id string, channelID snowflake.ID) {
			defer wg.Done()
			_, err := discordChannelGuildID(context.Background(), client, baseURL, "bot-secret", channelID, id)
			errs <- err
		}(id, channelID)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("bounded channel lookup: %v", err)
		}
	}
	if peak := maxActive.Load(); peak > int32(discordMaxConcurrentRemoteCalls) {
		t.Fatalf("max concurrent remote validations = %d, limit %d", peak, discordMaxConcurrentRemoteCalls)
	} else if peak < 2 {
		t.Fatalf("expected concurrent validations to make progress, peak = %d", peak)
	}
}

func TestDiscordSingleflightPanicCleansUpAndReleasesWaiters(t *testing.T) {
	resetDiscordCacheForTest(t)

	t.Run("channel", func(t *testing.T) {
		resetDiscordAccessCache()
		key := discordChannelCacheKey{baseURL: "https://discord.example", tokenFingerprint: "fp", channelID: "123"}
		started := make(chan struct{})
		release := make(chan struct{})
		first := make(chan error, 1)
		go func() {
			_, err := singleflightDiscordChannel(context.Background(), key, func() (string, error) {
				close(started)
				<-release
				panic("channel panic")
			})
			first <- err
		}()
		<-started
		waiter := make(chan error, 1)
		go func() {
			_, err := singleflightDiscordChannel(context.Background(), key, func() (string, error) {
				return "", errors.New("waiter should not fetch")
			})
			waiter <- err
		}()
		time.Sleep(10 * time.Millisecond)
		close(release)
		for name, result := range map[string]<-chan error{"owner": first, "waiter": waiter} {
			err := <-result
			if err == nil || !strings.Contains(err.Error(), "panicked") {
				t.Fatalf("%s error = %v, want panic error", name, err)
			}
		}
		discordValidationCache.mu.Lock()
		remaining := len(discordValidationCache.channelCalls)
		discordValidationCache.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("in-flight channel calls leaked after panic: %d", remaining)
		}
	})

	t.Run("guild", func(t *testing.T) {
		resetDiscordAccessCache()
		key := discordGuildCacheKey{baseURL: "https://discord.example", userID: 7, channelID: "123", tokenFingerprint: "fp"}
		started := make(chan struct{})
		release := make(chan struct{})
		first := make(chan error, 1)
		go func() {
			first <- singleflightDiscordGuild(context.Background(), key, func() error {
				close(started)
				<-release
				panic("guild panic")
			})
		}()
		<-started
		waiter := make(chan error, 1)
		go func() {
			waiter <- singleflightDiscordGuild(context.Background(), key, func() error {
				return errors.New("waiter should not fetch")
			})
		}()
		time.Sleep(10 * time.Millisecond)
		close(release)
		for name, result := range map[string]<-chan error{"owner": first, "waiter": waiter} {
			err := <-result
			if err == nil || !strings.Contains(err.Error(), "panicked") {
				t.Fatalf("%s error = %v, want panic error", name, err)
			}
		}
		discordValidationCache.mu.Lock()
		remaining := len(discordValidationCache.guildCalls)
		discordValidationCache.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("in-flight guild calls leaked after panic: %d", remaining)
		}
	})
}

func TestDiscordSingleflightInFlightMapsAreBounded(t *testing.T) {
	resetDiscordCacheForTest(t)
	previousLimit := discordAccessInFlightLimit
	discordAccessInFlightLimit = 1
	t.Cleanup(func() {
		discordAccessInFlightLimit = previousLimit
		resetDiscordAccessCache()
	})

	t.Run("channel", func(t *testing.T) {
		resetDiscordAccessCache()
		key1 := discordChannelCacheKey{baseURL: "https://discord.example", tokenFingerprint: "fp", channelID: "1"}
		key2 := discordChannelCacheKey{baseURL: "https://discord.example", tokenFingerprint: "fp", channelID: "2"}
		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := singleflightDiscordChannel(context.Background(), key1, func() (string, error) {
				close(started)
				<-release
				return "900", nil
			})
			done <- err
		}()
		<-started
		if _, err := singleflightDiscordChannel(context.Background(), key2, func() (string, error) {
			return "", errors.New("overflow fetch should not run")
		}); err == nil || !strings.Contains(err.Error(), "too many concurrent channel lookups") {
			t.Fatalf("expected bounded channel lookup error, got %v", err)
		}
		discordValidationCache.mu.Lock()
		inFlight := len(discordValidationCache.channelCalls)
		discordValidationCache.mu.Unlock()
		if inFlight != 1 {
			t.Fatalf("in-flight channel calls = %d, want 1", inFlight)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("first channel lookup: %v", err)
		}
		discordValidationCache.mu.Lock()
		inFlight = len(discordValidationCache.channelCalls)
		discordValidationCache.mu.Unlock()
		if inFlight != 0 {
			t.Fatalf("in-flight channel calls after completion = %d, want 0", inFlight)
		}
	})

	t.Run("guild", func(t *testing.T) {
		resetDiscordAccessCache()
		key1 := discordGuildCacheKey{baseURL: "https://discord.example", userID: 7, channelID: "1", tokenFingerprint: "fp"}
		key2 := discordGuildCacheKey{baseURL: "https://discord.example", userID: 7, channelID: "2", tokenFingerprint: "fp"}
		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- singleflightDiscordGuild(context.Background(), key1, func() error {
				close(started)
				<-release
				return nil
			})
		}()
		<-started
		if err := singleflightDiscordGuild(context.Background(), key2, func() error {
			return errors.New("overflow fetch should not run")
		}); err == nil || !strings.Contains(err.Error(), "too many concurrent guild lookups") {
			t.Fatalf("expected bounded guild lookup error, got %v", err)
		}
		discordValidationCache.mu.Lock()
		inFlight := len(discordValidationCache.guildCalls)
		discordValidationCache.mu.Unlock()
		if inFlight != 1 {
			t.Fatalf("in-flight guild calls = %d, want 1", inFlight)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("first guild lookup: %v", err)
		}
		discordValidationCache.mu.Lock()
		inFlight = len(discordValidationCache.guildCalls)
		discordValidationCache.mu.Unlock()
		if inFlight != 0 {
			t.Fatalf("in-flight guild calls after completion = %d, want 0", inFlight)
		}
	})
}

func TestDiscordAccountUnlinkHookInvalidatesUserCache(t *testing.T) {
	resetDiscordCacheForTest(t)
	var requests atomic.Int32
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/@me/guilds" {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `[{"id":"900","name":"Guild"}]`)
	}))
	client, _, baseURL, err := discordBotRESTDetails()
	if err != nil {
		t.Fatalf("bot REST details: %v", err)
	}
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "1m")
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-a"); err != nil {
		t.Fatalf("prime user cache: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests after prime = %d, want 1", requests.Load())
	}

	catalog := workflow.NewCatalog()
	if err := registerDiscord(catalog, newTestDiscordRuntime()); err != nil {
		t.Fatalf("register discord: %v", err)
	}
	hook, ok := catalog.AccountUnlinkHook(discordService)
	if !ok {
		t.Fatal("discord account unlink hook is not registered")
	}
	hook.AccountUnlinked(7)
	if err := discordCheckGuildAccess(context.Background(), client, baseURL, 7, "123", "900", "token-a"); err != nil {
		t.Fatalf("guild check after unlink hook: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests after unlink hook = %d, want 2 (cache invalidated)", requests.Load())
	}
}
