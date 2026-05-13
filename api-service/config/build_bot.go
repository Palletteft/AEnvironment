package config

import (
	"net"
	"strconv"
)

const (
	DefaultBuildBotPort = 8089
)

func BuildBotPort(override int) int {
	if override > 0 {
		return override
	}
	if AppCf.BuildBotConfig != nil && AppCf.BuildBotConfig.Port > 0 {
		return AppCf.BuildBotConfig.Port
	}
	return DefaultBuildBotPort
}

func BuildBotHTTPTargets(portOverride int) []string {
	return buildBotTargets("http", BuildBotPort(portOverride))
}

func buildBotTargets(scheme string, port int) []string {
	ips := configuredBuildBotTargetIPs()
	targets := make([]string, 0, len(ips))
	for _, ip := range ips {
		if ip == "" {
			continue
		}
		targets = append(targets, scheme+"://"+net.JoinHostPort(ip, strconv.Itoa(port)))
	}
	return targets
}

func configuredBuildBotTargetIPs() []string {
	if AppCf.BuildBotConfig != nil && len(AppCf.BuildBotConfig.Targets) > 0 {
		ips := make([]string, 0, len(AppCf.BuildBotConfig.Targets))
		for _, target := range AppCf.BuildBotConfig.Targets {
			if target.IP != "" {
				ips = append(ips, target.IP)
			}
		}
		if len(ips) > 0 {
			return ips
		}
	}
	return nil
}
