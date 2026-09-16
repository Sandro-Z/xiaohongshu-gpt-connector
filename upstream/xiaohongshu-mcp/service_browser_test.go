package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBrowserSlotQueueHonorsContextCancellation(t *testing.T) {
	service := NewXiaohongshuService()
	release, _, err := service.acquireBrowserSlot(context.Background())
	require.NoError(t, err)
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	secondRelease, _, err := service.acquireBrowserSlot(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, secondRelease)
	require.Equal(t, 1, cap(service.browserSlots))
}

func TestBrowserSlotKeepsMaximumActiveBrowserTasksAtOne(t *testing.T) {
	service := NewXiaohongshuService()
	const workers = 12
	start := make(chan struct{})
	var active atomic.Int32
	var maximum atomic.Int32
	var waitGroup sync.WaitGroup

	for range workers {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			release, _, err := service.acquireBrowserSlot(context.Background())
			require.NoError(t, err)
			current := active.Add(1)
			for {
				observed := maximum.Load()
				if current <= observed || maximum.CompareAndSwap(observed, current) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			active.Add(-1)
			release()
		}()
	}

	close(start)
	waitGroup.Wait()
	require.Equal(t, int32(1), maximum.Load())
}

func TestLoginStatusCacheCopiesValuesAndExpires(t *testing.T) {
	service := NewXiaohongshuService()
	service.storeLoginStatus(&LoginStatusResponse{IsLoggedIn: true, Username: "cached"})

	status, ok := service.cachedLoginStatus(time.Now())
	require.True(t, ok)
	require.Equal(t, "cached", status.Username)
	status.Username = "mutated"

	again, ok := service.cachedLoginStatus(time.Now())
	require.True(t, ok)
	require.Equal(t, "cached", again.Username)

	_, ok = service.cachedLoginStatus(time.Now().Add(loginStatusCacheTTL))
	require.False(t, ok)
}

func TestCachedLoginStatusDoesNotQueueAnotherBrowser(t *testing.T) {
	service := NewXiaohongshuService()
	service.storeLoginStatus(&LoginStatusResponse{IsLoggedIn: true, Username: "cached"})
	release, _, err := service.acquireBrowserSlot(context.Background())
	require.NoError(t, err)
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	status, err := service.CachedLoginStatus(ctx)
	require.NoError(t, err)
	require.True(t, status.IsLoggedIn)
	require.Equal(t, "cached", status.Username)
}
