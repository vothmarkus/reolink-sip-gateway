package baichuan

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const msgIDChannelInfo = 145
const hostControlChannel = 250

// NVRSlot is the recorder's one-based slot and the corresponding Baichuan ID.
type NVRSlot struct {
	Number int    `json:"number"`
	ID     uint8  `json:"id"`
	Name   string `json:"name"`
}

// DiscoverNVRSlots reads the channel inventory pushed by some NVRs at login.
// The channelId and the slot index can differ. The recorder owns this mapping.
func DiscoverNVRSlots(ctx context.Context, cfg Config) ([]NVRSlot, error) {
	cfg.ControlChannel = hostControlChannel
	client, err := dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	messages, unsubscribe := client.Subscribe(msgIDChannelInfo)
	defer unsubscribe()
	client.startReading()
	if err := client.Login(ctx); err != nil {
		return nil, err
	}
	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()
	for {
		var message *Message
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-client.Done():
			// A recorder may close right after sending its inventory.
			select {
			case message = <-messages:
			default:
				return nil, client.Err()
			}
		case <-timer.C:
			return nil, errors.New("NVR did not report its channel list")
		case message = <-messages:
		}
		slots, err := parseNVRSlots(message.XML)
		if err == nil && len(slots) > 0 {
			return slots, nil
		}
	}
}

func parseNVRSlots(body string) ([]NVRSlot, error) {
	if len(body) > 128*1024 {
		return nil, errors.New("channel list exceeds 128 KiB")
	}
	var response struct {
		Channels []struct {
			ID    *int   `xml:"channelId"`
			Slot  int    `xml:"index"`
			Name  string `xml:"devName"`
			State string `xml:"state"`
		} `xml:"ChannelInfoList>ChannelInfo"`
	}
	if err := xml.Unmarshal([]byte(body), &response); err != nil {
		return nil, errors.New("invalid NVR channel list")
	}
	slots := make([]NVRSlot, 0, len(response.Channels))
	bySlot := make(map[int]uint8)
	byID := make(map[uint8]int)
	for _, entry := range response.Channels {
		if entry.ID == nil || *entry.ID < 0 || *entry.ID > 255 || entry.Slot < 1 || entry.Slot > 256 ||
			strings.EqualFold(strings.TrimSpace(entry.State), "none") {
			continue
		}
		id := uint8(*entry.ID)
		if previous, found := bySlot[entry.Slot]; found {
			if previous != id {
				return nil, fmt.Errorf("NVR reported multiple cameras for slot %d", entry.Slot)
			}
			continue
		}
		if previous, found := byID[id]; found && previous != entry.Slot {
			return nil, fmt.Errorf("NVR reported camera ID %d in multiple slots", id)
		}
		bySlot[entry.Slot], byID[id] = id, entry.Slot
		slots = append(slots, NVRSlot{Number: entry.Slot, ID: id, Name: strings.Join(strings.Fields(entry.Name), " ")})
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Number < slots[j].Number })
	return slots, nil
}
