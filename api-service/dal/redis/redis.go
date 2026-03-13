package redis

import (
	"context"
	"fmt"
	"log"

	"api-service/config"

	"github.com/go-redis/redis/v8"
)

var Client *redis.Client

func Init() error {
	rc := config.AppCf.RedisConfig
	if rc == nil {
		log.Println("redis config is nil, skipping redis init")
		return nil
	}

	addr := fmt.Sprintf("%s:%d", rc.Host, rc.Port)
	opts := &redis.Options{
		Addr: addr,
	}
	if rc.Password != "" {
		opts.Password = rc.Password
	}

	Client = redis.NewClient(opts)

	if _, err := Client.Ping(context.Background()).Result(); err != nil {
		log.Printf("WARNING: redis at %s is not reachable, running without redis: %v", addr, err)
		Client = nil
		return nil
	}

	log.Printf("connected to redis at %s", addr)
	return nil
}
