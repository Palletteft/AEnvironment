package common

import (
	"os"
	"strconv"
)

const (
	compassBaseURLLive = "https://compass.llm.shopee.io"
	compassBaseURLTest = "https://compass.llm.test.shopee.io"
)

func ParseInt64(number string) int64 {
	n, _ := strconv.ParseInt(number, 10, 64)
	return n
}

func ParseInt(number string) int {
	n, _ := strconv.ParseInt(number, 10, 64)
	return int(n)
}

func ParseFloat64(number string) float64 {
	n, _ := strconv.ParseFloat(number, 64)
	return n
}

func ToString(value interface{}) string {
	switch v := value.(type) {
	case string:
		return v
	case int:
		return strconv.FormatInt(int64(v), 10)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	}
	return ""
}

func Env() string {
	env := os.Getenv("env")
	if env == "" {
		env = "dev"
	}
	return env
}

func IsInLive() bool {
	return Env() == "live"
}

func IsInLiveish() bool {
	return Env() == "liveish"
}

func CompassBaseURL() string {
	if v := os.Getenv("COMPASS_BASE_URL"); v != "" {
		return v
	}
	if IsInLive() {
		return compassBaseURLLive
	}
	return compassBaseURLTest
}

func GetServiceName() string {
	name := os.Getenv("SERVICE_NAME")
	if name == "" {
		name = "dev"
	}
	return name
}
