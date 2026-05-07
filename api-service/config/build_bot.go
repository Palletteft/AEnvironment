package config

import (
	"net"
	"strconv"
)

const (
	DefaultBuildBotPort       = 8089
	DefaultBuildBotDockerPort = 2375
)

var defaultBuildBotTargetIPs = []string{
	"10.161.52.101",
	"10.161.52.102",
	"10.161.52.103",
	"10.161.52.104",
	"10.161.52.105",
	"10.161.52.107",
	"10.161.52.68",
	"10.161.52.69",
	"10.161.52.70",
	"10.161.52.71",
	"10.161.52.72",
}

func BuildBotPort(override int) int {
	if override > 0 {
		return override
	}
	if AppCf.BuildBotConfig != nil && AppCf.BuildBotConfig.Port > 0 {
		return AppCf.BuildBotConfig.Port
	}
	return DefaultBuildBotPort
}

func BuildBotDockerPort(override int) int {
	if override > 0 {
		return override
	}
	if AppCf.BuildBotConfig != nil && AppCf.BuildBotConfig.DockerPort > 0 {
		return AppCf.BuildBotConfig.DockerPort
	}
	return DefaultBuildBotDockerPort
}

func BuildBotHTTPTargets(portOverride int) []string {
	return buildBotTargets("http", BuildBotPort(portOverride))
}

func BuildBotDockerHosts(portOverride int) []string {
	return buildBotTargets("tcp", BuildBotDockerPort(portOverride))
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
	return append([]string(nil), defaultBuildBotTargetIPs...)
}
