package livelaravel

import (
	"context"

	"go.laravel.com/redis"

	live "github.com/paulmanoni/laravel-go-liveview"
)

// RedisBus is a live.Bus on Redis pub/sub, so Listen and Publish reach
// every app server that shares the Redis:
//
//	livelaravel.New(livelaravel.Config{Bus: livelaravel.RedisBus(client)})
//
// Topics are prefixed with "live:". Messages published while a server
// is cut off from Redis don't reach it, as with any pub/sub.
func RedisBus(c redis.Client) live.Bus { return redisBus{c} }

type redisBus struct{ c redis.Client }

func (b redisBus) Publish(ctx context.Context, topic string, data []byte) error {
	return b.c.Publish(ctx, "live:"+topic, data).Err()
}

func (b redisBus) Subscribe(ctx context.Context, topic string) (<-chan []byte, error) {
	ps := b.c.Subscribe(ctx, "live:"+topic)
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, err
	}
	out := make(chan []byte)
	go func() {
		defer close(out)
		defer ps.Close()
		in := ps.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case m, ok := <-in:
				if !ok {
					return
				}
				select {
				case out <- []byte(m.Payload):
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
