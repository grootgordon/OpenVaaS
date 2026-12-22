package mps

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// DefaultQueuePrefix is prepended to the capability class to form the Redis
// key of a queue.
const DefaultQueuePrefix = "openvaas:mps:queue:"

// JobQueue hands job ids to workers. It only ever holds ids: the database
// remains the only source of truth for job state, and the dispatcher is the
// only writer (DESIGN-PLATFORM.md 7.3/7.4). Every operation touches a
// single key so the same code runs against a standalone server and a
// cluster.
type JobQueue interface {
	// Push appends a job id to the tail of the class's queue.
	Push(ctx context.Context, class, jobID string) error
	// Pop blocks for up to timeout waiting for the oldest job id of the
	// class. It returns "" without an error when the wait timed out.
	Pop(ctx context.Context, class string, timeout time.Duration) (string, error)
	// Len returns the number of ids currently waiting.
	Len(ctx context.Context, class string) (int64, error)
	// IDs returns the ids currently waiting. The reconciliation uses it to
	// tell an id that was lost from one that is still queued.
	IDs(ctx context.Context, class string) ([]string, error)
	Close() error
}

type redisJobQueue struct {
	c      redis.UniversalClient
	prefix string
}

// NewRedisJobQueue wraps a Redis client (standalone or cluster).
func NewRedisJobQueue(c redis.UniversalClient, prefix string) JobQueue {
	if prefix == "" {
		prefix = DefaultQueuePrefix
	}
	return &redisJobQueue{c: c, prefix: prefix}
}

func (q *redisJobQueue) key(class string) string {
	if class == "" {
		class = DefaultCapabilityClass
	}
	return q.prefix + class
}

func (q *redisJobQueue) Push(ctx context.Context, class, jobID string) error {
	return q.c.LPush(ctx, q.key(class), jobID).Err()
}

func (q *redisJobQueue) Pop(ctx context.Context, class string, timeout time.Duration) (string, error) {
	// LPUSH + BRPOP: the oldest id is popped first.
	res, err := q.c.BRPop(ctx, timeout, q.key(class)).Result()
	if err == redis.Nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(res) != 2 {
		return "", nil
	}
	return strings.TrimSpace(res[1]), nil
}

func (q *redisJobQueue) Len(ctx context.Context, class string) (int64, error) {
	return q.c.LLen(ctx, q.key(class)).Result()
}

func (q *redisJobQueue) IDs(ctx context.Context, class string) ([]string, error) {
	return q.c.LRange(ctx, q.key(class), 0, -1).Result()
}

func (q *redisJobQueue) Close() error { return q.c.Close() }
