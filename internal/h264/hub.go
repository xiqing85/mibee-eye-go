package h264

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// dropLogInterval is how often StartDropLogger reports slow subscribers.
const dropLogInterval = 30 * time.Second

// AccessUnit represents a complete H.264 access unit (one or more NALUs).
type AccessUnit struct {
	NALUs     []NALU
	Timestamp time.Time
	KeyFrame  bool // True if contains IDR
}

// Subscriber receives access units from the hub.
type Subscriber struct {
	// ID is unique per subscription ("<name>#<n>") and is the key used by
	// Unsubscribe.
	ID string
	// Name is the human-readable role given at subscribe time ("mse:main",
	// "ai-decoder", ...), stable across reconnects so metrics can group by it.
	Name    string
	Channel chan AccessUnit
	cancel  context.CancelFunc

	// dropped counts units lost because this subscriber's channel was full.
	// Consumers that serialize the stream (MSE fMP4) must watch it: a lost
	// unit leaves a reference-frame hole and only an IDR realigns decoders.
	dropped atomic.Uint64
	// lastDelivery is the last time an AU was handed to this subscriber
	// (UnixNano). A successful hand-off means the consumer had drained
	// buffer space, so it is a cheap lower bound on the last consume time
	// without every consumer having to mark reads.
	lastDelivery atomic.Int64
}

// SubscriberStat is a point-in-time view of one subscription.
type SubscriberStat struct {
	ID           string
	Name         string
	Dropped      uint64
	Buffered     int
	Capacity     int
	LastDelivery time.Time
}

// Dropped reports how many access units were dropped for this subscriber
// because its channel buffer was full.
func (s *Subscriber) Dropped() uint64 {
	return s.dropped.Load()
}

// AUHub fans out access units to multiple subscribers.
// Thread-safe via embedded mutex.
type AUHub struct {
	mu                   sync.Mutex
	subscribers          map[string]*Subscriber
	nextID               int
	droppedAUs           atomic.Uint64 // total dropped AUs across all subscribers
	subscriberBufferSize int
}

func NewAUHub() *AUHub {
	return NewAUHubWithSize(64)
}

// NewAUHubWithSize creates a new access-unit fan-out hub with the given subscriber buffer size.
func NewAUHubWithSize(size int) *AUHub {
	return &AUHub{
		subscribers:          make(map[string]*Subscriber),
		subscriberBufferSize: size,
	}
}

// StartDropLogger periodically logs per-subscriber dropped AU statistics.
// Call once at startup; cancel via ctx to stop.
func (h *AUHub) StartDropLogger(ctx context.Context) {
	h.startDropLogger(ctx, dropLogInterval)
}

// startDropLogger is StartDropLogger with an injectable interval (tests).
// Only subscribers with drops in the interval are logged, so a healthy hub
// stays silent.
func (h *AUHub) startDropLogger(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		prev := make(map[string]uint64)
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				stats := h.SubscriberStats()
				seen := make(map[string]bool, len(stats))
				for _, s := range stats {
					seen[s.ID] = true
					delta := s.Dropped - prev[s.ID]
					prev[s.ID] = s.Dropped
					if delta == 0 {
						continue
					}
					idle := time.Duration(0)
					if !s.LastDelivery.IsZero() {
						idle = now.Sub(s.LastDelivery).Round(time.Second)
					}
					slog.Warn("h264: AUs dropped (slow subscriber)",
						"subscriber", s.Name,
						"id", s.ID,
						"dropped", delta,
						"dropped_total", s.Dropped,
						"buffer", fmt.Sprintf("%d/%d", s.Buffered, s.Capacity),
						"last_delivery_age", idle)
				}
				for id := range prev {
					if !seen[id] {
						delete(prev, id)
					}
				}
			}
		}
	}()
}

// Write adds an access unit to the hub for distribution.
// Non-blocking: drops AU to a subscriber if its channel buffer is full.
func (h *AUHub) Write(au AccessUnit) {
	h.mu.Lock()
	defer h.mu.Unlock()

	now := time.Now().UnixNano()
	for _, sub := range h.subscribers {
		select {
		case sub.Channel <- au:
			sub.lastDelivery.Store(now)
		default:
			// Subscriber too slow — drop frame to avoid blocking the writer.
			// Per-subscriber count lets the consumer detect the hole.
			sub.dropped.Add(1)
			h.droppedAUs.Add(1)
		}
	}
}

// DroppedAUs returns the total number of access units dropped due to slow subscribers.
func (h *AUHub) DroppedAUs() uint64 {
	return h.droppedAUs.Load()
}

// Subscribe registers a new subscriber with the default "unnamed" role.
// The subscriber is automatically removed when ctx is cancelled.
func (h *AUHub) Subscribe(ctx context.Context) *Subscriber {
	return h.SubscribeNamed(ctx, "unnamed")
}

// SubscribeNamed registers a new subscriber under a human-readable role
// name ("mse:main", "ai-decoder", ...). The name is stable across
// reconnects, so logs and metrics can attribute drops to a consumer kind.
// The subscriber is automatically removed when ctx is cancelled.
func (h *AUHub) SubscribeNamed(ctx context.Context, name string) *Subscriber {
	if name == "" {
		name = "unnamed"
	}
	h.mu.Lock()
	h.nextID++
	id := fmt.Sprintf("%s#%d", name, h.nextID)
	ctx, cancel := context.WithCancel(ctx)

	sub := &Subscriber{
		ID:      id,
		Name:    name,
		Channel: make(chan AccessUnit, h.subscriberBufferSize),
		cancel:  cancel,
	}
	h.subscribers[id] = sub
	h.mu.Unlock()

	go func() {
		defer h.Unsubscribe(id)
		<-ctx.Done()
	}()

	return sub
}

func (h *AUHub) Unsubscribe(id string) {
	h.mu.Lock()
	sub, ok := h.subscribers[id]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.subscribers, id)
	close(sub.Channel)
	h.mu.Unlock()
	sub.cancel()
}

// SubscriberCount returns the current number of active subscribers.
func (h *AUHub) SubscriberCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}

// SubscriberStats returns a snapshot of every active subscriber, sorted by
// name then ID so logs and metrics are deterministic.
func (h *AUHub) SubscriberStats() []SubscriberStat {
	h.mu.Lock()
	stats := make([]SubscriberStat, 0, len(h.subscribers))
	for _, sub := range h.subscribers {
		stat := SubscriberStat{
			ID:       sub.ID,
			Name:     sub.Name,
			Dropped:  sub.dropped.Load(),
			Buffered: len(sub.Channel),
			Capacity: cap(sub.Channel),
		}
		if ns := sub.lastDelivery.Load(); ns != 0 {
			stat.LastDelivery = time.Unix(0, ns)
		}
		stats = append(stats, stat)
	}
	h.mu.Unlock()

	sort.Slice(stats, func(i, j int) bool {
		if stats[i].Name != stats[j].Name {
			return stats[i].Name < stats[j].Name
		}
		return stats[i].ID < stats[j].ID
	})
	return stats
}
