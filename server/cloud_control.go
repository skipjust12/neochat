package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// An approval and its browser response can land on different instances.
// Only opaque identifiers and short-lived control flags live here.
type CloudControl struct{ Redis *redis.Client }

func controlKey(kind, user, id string) string {
	return fmt.Sprintf("neo:%s:%x", kind, sha256.Sum256([]byte(user+"\x00"+id)))
}

func (c *CloudControl) answer(ctx context.Context, user, id string, allow bool) bool {
	value := "deny"
	if allow {
		value = "allow"
	}
	// First decision wins, even with multiple browser tabs.
	n, err := c.Redis.Eval(ctx, `if redis.call("GET", KEYS[1]) == "pending" then redis.call("SET",KEYS[1],ARGV[1],"EX",300) return 1 end return 0`, []string{controlKey("approval", user, id)}, value).Int()
	return err == nil && n == 1
}

func (c *CloudControl) wait(ctx context.Context, user, id string, show func()) bool {
	ctx, cancel := context.WithTimeout(ctx, approvalTimeout)
	defer cancel()
	key := controlKey("approval", user, id)
	if !c.Redis.SetNX(ctx, key, "pending", approvalTimeout).Val() {
		return false
	}
	show()
	tick := time.NewTicker(800 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			state, err := c.Redis.Get(ctx, key).Result()
			if err != nil {
				return false
			}
			if state != "pending" {
				return state == "allow"
			}
		}
	}
}

func stopKeys(user, id, key string) []string {
	var keys []string
	if id != "" {
		keys = append(keys, controlKey("stop", user, id))
	}
	if key != "" {
		keys = append(keys, controlKey("stop-request", user, key))
	}
	return keys
}

func (c *CloudControl) watchStop(ctx context.Context, j *streamJob) {
	keys := stopKeys(j.userID, j.id, j.key)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		for _, key := range keys {
			if c.Redis.Exists(ctx, key).Val() > 0 {
				j.cancel()
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-j.ended:
			return
		case <-tick.C:
		}
	}
}
