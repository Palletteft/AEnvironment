package dal

import (
	dalredis "api-service/dal/redis"
)

func Init() error {
	if err := dalredis.Init(); err != nil {
		return err
	}
	return nil
}
