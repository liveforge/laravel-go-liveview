package livelaravel

import (
	"context"
	"os"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// LIVE_REDIS_ADDR (host:port) runs this against a real Redis.
func TestRedisBus(t *testing.T) {
	addr := os.Getenv("LIVE_REDIS_ADDR")
	if addr == "" {
		t.Skip("LIVE_REDIS_ADDR not set")
	}
	c := goredis.NewClient(&goredis.Options{Addr: addr})
	defer c.Close()
	b := RedisBus(c)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := b.Subscribe(ctx, "orders.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(context.Background(), "orders.1", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ch:
		if string(got) != "hi" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("nothing arrived")
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("a message after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the channel stayed open after cancel")
	}
}
