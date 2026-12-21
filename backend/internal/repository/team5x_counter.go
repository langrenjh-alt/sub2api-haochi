package repository

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Both sets share a single Redis Cluster slot. Score by observation time, never
// by flush time. Each upstream 429 is also exactly one request on this account.
// A later successful retry must not move the time of that 429.
var team5xCountScript = redis.NewScript(`
local now,burst,long=tonumber(ARGV[1]),tonumber(ARGV[2]),tonumber(ARGV[3])
local cutoff=now-math.max(burst,long)
local function put(k,id,ms)
 if ms<=cutoff then return end
 local prior=redis.call('ZSCORE',k,id)
 if not prior or tonumber(prior)<ms then redis.call('ZADD',k,ms,id) end
end
for i=4,#ARGV,3 do
 put(KEYS[1],ARGV[i],tonumber(ARGV[i+1]))
 put(KEYS[2],ARGV[i],tonumber(ARGV[i+2]))
end
for i=1,2 do
 redis.call('ZREMRANGEBYSCORE',KEYS[i],'-inf',cutoff)
 redis.call('EXPIRE',KEYS[i],math.ceil(math.max(burst,long)/1000)+30)
end
local function count(k,window)
 return redis.call('ZCOUNT',k,'('..(now-window),now)
end
local last=redis.call('ZREVRANGEBYSCORE',KEYS[2],now,'-inf','WITHSCORES','LIMIT',0,1)
return {count(KEYS[1],burst),count(KEYS[2],burst),count(KEYS[1],long),count(KEYS[2],long),tonumber(last[2]) or 0}
`)

func (c *tempUnschedCache) CountTeam5xGuard(ctx context.Context, id int64, epoch string, p service.Team5xGuardPolicy, batch map[string]service.Team5xSample, now time.Time) (service.Team5xCounts, error) {
	var counts service.Team5xCounts
	digest := sha256.Sum256([]byte(epoch))
	key := fmt.Sprintf("team5x:429:{%d}:%d:%x", id, p.Revision, digest[:12])
	args := []any{now.UnixMilli(), p.BurstSeconds * 1000, p.SustainedSeconds * 1000}
	// Bound each script, even in a spike. Evaluate only after all chunks succeed.
	run := func() error {
		res, err := team5xCountScript.Run(ctx, c.rdb, []string{key + ":all", key + ":failed"}, args...).Int64Slice()
		if err != nil {
			return err
		}
		if len(res) != 5 {
			return fmt.Errorf("unexpected team5x count response")
		}
		counts = service.Team5xCounts{BurstTotal: int(res[0]), Burst429: int(res[1]), SustainedTotal: int(res[2]), Sustained429: int(res[3]), LastFailureMS: res[4]}
		args = args[:3]
		return nil
	}
	for request, sample := range batch {
		if len(args) >= 3+3*512 {
			if err := run(); err != nil {
				return service.Team5xCounts{}, err
			}
		}
		args = append(args, request, sample.SeenMS, sample.FailureMS)
	}
	if err := run(); err != nil {
		return service.Team5xCounts{}, err
	}
	return counts, nil
}
