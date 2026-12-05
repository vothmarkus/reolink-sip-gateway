package mobilebridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/vothmarkus/reolink-sip-gateway/internal/baichuan"
	"github.com/vothmarkus/reolink-sip-gateway/internal/config"
)

// DiscoverNVRSlots looks up the recorder's channel list using the camera fields
// alone. It never starts the gateway or changes the stored configuration.
func DiscoverNVRSlots(host string, port int32, user, password string) (string, error) {
	host, user = strings.TrimSpace(host), strings.TrimSpace(user)
	if host == "" || strings.ContainsAny(host, "/?# \t\r\n") || (strings.Contains(host, ":") && net.ParseIP(host) == nil) {
		return "", errors.New("NVR-Adresse ohne Port oder Pfad eingeben")
	}
	if port < 1 || port > 65535 {
		return "", errors.New("Basic-Service-Port muss zwischen 1 und 65535 liegen")
	}
	if user == "" || password == "" {
		return "", errors.New("NVR-Benutzer und Passwort eingeben")
	}

	slots, err := discoverNVRSlots(context.Background(), host, int(port), user, password)
	if err != nil {
		var status *baichuan.StatusError
		if errors.As(err, &status) && status.Code == 401 {
			return "", errors.New("NVR-Anmeldung abgelehnt. Bitte Benutzer und Passwort prüfen")
		}
		return "", errors.New("Keine Kanalliste empfangen. Prüfe NVR-Adresse und Basic Service oder trage den Kanal manuell ein")
	}
	data, err := json.Marshal(slots)
	return string(data), err
}

func resolveNVRChannel(ctx context.Context, cfg config.Config) config.Config {
	slots, err := discoverNVRSlots(ctx, cfg.ReolinkHost, cfg.BaichuanPort, cfg.ReolinkUsername, cfg.ReolinkPassword)
	if err != nil {
		return cfg
	}
	for _, slot := range slots {
		if slot.Number == cfg.NVRChannel+1 {
			cfg.NVRBaichuanChannel = &slot.ID
			break
		}
	}
	return cfg
}

func discoverNVRSlots(ctx context.Context, host string, port int, user, password string) ([]baichuan.NVRSlot, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return baichuan.DiscoverNVRSlots(ctx, baichuan.Config{
		Host: host, Port: port, Username: user, Password: password, Timeout: 2 * time.Second,
	})
}
