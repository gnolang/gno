package dial

import (
	"crypto/rand"
	"math/big"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generateRandomTimes generates random time intervals
func generateRandomTimes(t *testing.T, count int) []time.Time {
	t.Helper()

	const timeRange = 94608000 // 3 years

	var (
		maxRange = big.NewInt(time.Now().Unix() - timeRange)
		times    = make([]time.Time, 0, count)
	)

	for range count {
		n, err := rand.Int(rand.Reader, maxRange)
		require.NoError(t, err)

		randTime := time.Unix(n.Int64()+timeRange, 0)

		times = append(times, randTime)
	}

	return times
}

func TestQueue_Push(t *testing.T) {
	t.Parallel()

	var (
		timestamps = generateRandomTimes(t, 10)
		q          = NewQueue()
	)

	// Add the dial items
	for _, timestamp := range timestamps {
		q.Push(Item{
			Time: timestamp,
		})
	}

	assert.Len(t, q.items, len(timestamps))
}

func TestQueue_Peek(t *testing.T) {
	t.Parallel()

	t.Run("empty queue", func(t *testing.T) {
		t.Parallel()

		q := NewQueue()

		assert.Nil(t, q.Peek())
	})

	t.Run("existing item", func(t *testing.T) {
		t.Parallel()

		var (
			timestamps = generateRandomTimes(t, 100)
			q          = NewQueue()
		)

		// Add the dial items
		for _, timestamp := range timestamps {
			q.Push(Item{
				Time: timestamp,
			})
		}

		// Sort the initial list to find the best timestamp
		slices.SortFunc(timestamps, func(a, b time.Time) int {
			if a.Before(b) {
				return -1
			}

			if a.After(b) {
				return 1
			}

			return 0
		})

		assert.Equal(t, q.Peek().Time.Unix(), timestamps[0].Unix())
	})
}

func TestQueue_Pop(t *testing.T) {
	t.Parallel()

	t.Run("empty queue", func(t *testing.T) {
		t.Parallel()

		q := NewQueue()

		assert.Nil(t, q.Pop())
	})

	t.Run("existing item", func(t *testing.T) {
		t.Parallel()

		var (
			timestamps = generateRandomTimes(t, 100)
			q          = NewQueue()
		)

		// Add the dial items
		for _, timestamp := range timestamps {
			q.Push(Item{
				Time: timestamp,
			})
		}

		assert.Len(t, q.items, len(timestamps))

		// Sort the initial list to find the best timestamp
		slices.SortFunc(timestamps, func(a, b time.Time) int {
			if a.Before(b) {
				return -1
			}

			if a.After(b) {
				return 1
			}

			return 0
		})

		for index, timestamp := range timestamps {
			item := q.Pop()

			require.Len(t, q.items, len(timestamps)-1-index)

			assert.Equal(t, item.Time.Unix(), timestamp.Unix())
		}
	})
}

// generateAddr generates a dial address for a fresh peer ID on the given port
func generateAddr(t *testing.T, port uint16) *types.NetAddress {
	t.Helper()

	addr := types.NewNetAddressFromIPPort(net.ParseIP("127.0.0.1"), port)
	addr.ID = types.GenerateNodeKey().ID()

	return addr
}

func TestQueue_Remove(t *testing.T) {
	t.Parallel()

	t.Run("every item for the address is removed", func(t *testing.T) {
		t.Parallel()

		var (
			now    = time.Now()
			target = generateAddr(t, 26656)
			other  = generateAddr(t, 26657)
			q      = NewQueue()
		)

		q.Push(Item{Time: now, Address: target})
		q.Push(Item{Time: now.Add(time.Second), Address: other})
		q.Push(Item{Time: now.Add(2 * time.Second), Address: target})

		q.Remove(target)

		require.Len(t, q.items, 1)
		assert.Equal(t, other, q.items[0].Address)
	})

	t.Run("the remaining items keep their order", func(t *testing.T) {
		t.Parallel()

		var (
			now    = time.Now()
			target = generateAddr(t, 26656)
			first  = generateAddr(t, 26657)
			second = generateAddr(t, 26658)
			q      = NewQueue()
		)

		q.Push(Item{Time: now, Address: first})
		q.Push(Item{Time: now.Add(time.Second), Address: target})
		q.Push(Item{Time: now.Add(2 * time.Second), Address: second})

		q.Remove(target)

		require.Len(t, q.items, 2)
		assert.Equal(t, first, q.Pop().Address)
		assert.Equal(t, second, q.Pop().Address)
	})

	t.Run("the same peer on another address is kept", func(t *testing.T) {
		t.Parallel()

		var (
			now     = time.Now()
			target  = generateAddr(t, 26656)
			sibling = *target
			q       = NewQueue()
		)

		// The same peer ID, on another port
		sibling.Port = 26657

		q.Push(Item{Time: now, Address: target})
		q.Push(Item{Time: now.Add(time.Second), Address: &sibling})

		q.Remove(target)

		require.Len(t, q.items, 1)
		assert.Equal(t, &sibling, q.items[0].Address)
	})

	t.Run("no-op when the address is not queued", func(t *testing.T) {
		t.Parallel()

		var (
			queued = generateAddr(t, 26656)
			q      = NewQueue()
		)

		q.Push(Item{Time: time.Now(), Address: queued})

		q.Remove(generateAddr(t, 26657))

		require.Len(t, q.items, 1)
		assert.Equal(t, queued, q.items[0].Address)
	})
}

func TestQueue_PushBounded(t *testing.T) {
	t.Parallel()

	t.Run("a popped or removed item frees one slot of its source", func(t *testing.T) {
		t.Parallel()

		var (
			addrs = make([]*types.NetAddress, 0, 5)
			q     = NewQueue()
		)

		for port := range uint16(cap(addrs)) {
			addrs = append(addrs, generateAddr(t, 26656+port))
		}

		push := func(addr *types.NetAddress) error {
			return q.PushBounded(Item{Address: addr, Source: "source"}, 10, 2)
		}

		require.NoError(t, push(addrs[0]))
		require.NoError(t, push(addrs[1]))
		require.ErrorIs(t, push(addrs[2]), errSourceFull)

		// The dial loop takes the head
		require.NotNil(t, q.PopDue(time.Now()))
		require.NoError(t, push(addrs[2]))
		require.ErrorIs(t, push(addrs[3]), errSourceFull)

		q.Remove(addrs[2])
		require.NoError(t, push(addrs[3]))
		assert.ErrorIs(t, push(addrs[4]), errSourceFull)
	})

	t.Run("an item with no source is bound by maxLen alone", func(t *testing.T) {
		t.Parallel()

		q := NewQueue()

		assert.NoError(t, q.PushBounded(Item{Address: generateAddr(t, 26656)}, 10, 0))
	})

	t.Run("an address already queued is skipped with room left", func(t *testing.T) {
		t.Parallel()

		var (
			queued = generateAddr(t, 26656)
			q      = NewQueue()
		)

		require.NoError(t, q.PushBounded(Item{Address: queued, Source: "source"}, 10, 10))

		assert.ErrorIs(t, q.PushBounded(Item{Address: queued, Source: "source"}, 10, 10), ErrQueued)
		assert.Equal(t, 1, q.Len())
	})

	t.Run("a full queue refuses before the address is searched", func(t *testing.T) {
		t.Parallel()

		const maxLen = 3

		var (
			queued = generateAddr(t, 26656)
			q      = NewQueue()
		)

		require.NoError(t, q.PushBounded(Item{Address: queued}, maxLen, maxLen))

		for port := range uint16(maxLen - 1) {
			require.NoError(t, q.PushBounded(Item{Address: generateAddr(t, 26657+port)}, maxLen, maxLen))
		}

		assert.ErrorIs(t, q.PushBounded(Item{Address: queued}, maxLen, maxLen), errQueueFull)
	})

	concurrentTable := []struct {
		name                 string
		source               string
		maxLen, maxPerSource int
		want                 int
	}{
		{"concurrent callers cannot pass maxLen together", "", 10, 10, 10},
		{"concurrent callers cannot pass maxPerSource together", "source", 100, 5, 5},
	}

	for _, testCase := range concurrentTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var (
				q     = NewQueue()
				start = make(chan struct{})
				wg    sync.WaitGroup
			)

			// One item per goroutine, all released together
			for port := range uint16(64) {
				item := Item{Address: generateAddr(t, 26656+port), Source: testCase.source}

				wg.Go(func() {
					<-start
					_ = q.PushBounded(item, testCase.maxLen, testCase.maxPerSource)
				})
			}

			close(start)
			wg.Wait()

			assert.Equal(t, testCase.want, q.Len())
		})
	}
}

func TestQueue_PopDue(t *testing.T) {
	t.Parallel()

	t.Run("empty queue", func(t *testing.T) {
		t.Parallel()

		q := NewQueue()

		assert.Nil(t, q.PopDue(time.Now()))
	})

	t.Run("head not due", func(t *testing.T) {
		t.Parallel()

		var (
			now = time.Now()
			q   = NewQueue()
		)

		q.Push(Item{Time: now.Add(time.Minute), Address: generateAddr(t, 26656)})

		assert.Nil(t, q.PopDue(now))
		assert.Len(t, q.items, 1)
	})

	t.Run("head due", func(t *testing.T) {
		t.Parallel()

		var (
			now   = time.Now()
			due   = generateAddr(t, 26656)
			later = generateAddr(t, 26657)
			q     = NewQueue()
		)

		q.Push(Item{Time: now, Address: due})
		q.Push(Item{Time: now.Add(time.Minute), Address: later})

		item := q.PopDue(now)

		require.NotNil(t, item)
		assert.Equal(t, due, item.Address)
		assert.Len(t, q.items, 1)
	})
}
