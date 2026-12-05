package mobilebridge

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/vothmarkus/reolink-sip-gateway/internal/baichuan"
	statuspkg "github.com/vothmarkus/reolink-sip-gateway/internal/status"
)

func TestNVRDoorbellOnSlotTwoDialsWithLiveImageDisabled(t *testing.T) {
	s := androidSettings()
	invite := configureMockParallelSIP(t, &s)
	port, ring := mockNVR(t, s.Reolink.Password)
	s.Reolink.Host, s.Reolink.BaichuanPort, s.Reolink.Mode, s.Reolink.Channel = "127.0.0.1", port, "nvr", 2
	g, err := Start(encodeSettings(t, s), t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Stop()

	state := waitGatewayStatus(t, g, func(s statuspkg.APIStatus) bool {
		return s.Controls.TestCallAvailable && s.Gateway.TriggerConnected
	})
	if state.Gateway.TriggerEvents.NVRSlot != 2 || state.Gateway.TriggerEvents.ChannelID != 7 {
		t.Fatalf("wrong NVR mapping: %+v", state.Gateway.TriggerEvents)
	}
	ring <- 0
	state = waitGatewayStatus(t, g, func(s statuspkg.APIStatus) bool {
		return s.Gateway.TriggerEvents.LastVisitorChannelID != nil
	})
	if state.Gateway.TriggerEvents.Emitted != 0 || state.Gateway.LastVisitorEvent != nil {
		t.Fatalf("channel one triggered a call: %+v", state.Gateway)
	}
	ring <- 7
	select {
	case <-invite:
	case <-time.After(4 * time.Second):
		t.Fatal("ring on the doorbell channel never reached SIP")
	}
	waitGatewayStatus(t, g, func(s statuspkg.APIStatus) bool {
		return s.Gateway.TriggerEvents.Emitted == 1 && s.Gateway.LastVisitorEvent != nil && s.Call.EndedAt != nil
	})
	if !g.IsRunning() {
		t.Fatal("ring stopped the gateway")
	}
}

func mockNVR(t *testing.T, password string) (int, chan<- uint8) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rings := make(chan uint8, 2)
	stop := make(chan struct{})
	finished := make(chan error, 1)
	go func() { finished <- serveMockNVR(listener, password, rings, stop) }()
	t.Cleanup(func() {
		close(stop)
		listener.Close()
		if err := <-finished; err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	return listener.Addr().(*net.TCPAddr).Port, rings
}

func serveMockNVR(listener net.Listener, password string, rings <-chan uint8, stop <-chan struct{}) error {
	const nonce = "nvr-doorbell-test"
	key := baichuan.DeriveAESKey(nonce, password)
	login := func(conn net.Conn) error {
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		request, err := readNVRRequest(conn, 1, 250)
		if err != nil {
			return err
		}
		body := baichuan.BCXOR(250, []byte(`<body><Encryption><nonce>`+nonce+`</nonce></Encryption></body>`))
		if err := writeNVRFrame(conn, 1, 250, request, 0xDD02, 0x6614, body); err != nil {
			return err
		}
		request, err = readNVRRequest(conn, 1, 250)
		if err != nil {
			return err
		}
		return writeNVRFrame(conn, 1, 250, request, 200, 0x6414, nil)
	}
	push := func(conn net.Conn, command uint32, body string) error {
		block, _ := aes.NewCipher(key[:])
		data := []byte(body)
		cipher.NewCFBEncrypter(block, []byte("0123456789abcdef")).XORKeyStream(data, data)
		return writeNVRFrame(conn, command, 250, 500, 200, 0x6414, data)
	}

	for _, discovery := range []bool{true, false} {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		if err := login(conn); err != nil {
			conn.Close()
			return err
		}
		if discovery {
			err := push(conn, 145, `<body><ChannelInfoList>
<ChannelInfo><channelId>0</channelId><index>1</index><devName>Garage</devName><state>connect</state></ChannelInfo>
<ChannelInfo><channelId>7</channelId><index>2</index><devName>Haustür</devName><state>connect</state></ChannelInfo>
</ChannelInfoList></body>`)
			conn.Close()
			if err != nil {
				return err
			}
			continue
		}
		defer conn.Close()
		request, err := readNVRRequest(conn, 31, 251)
		if err != nil {
			return err
		}
		if err := writeNVRFrame(conn, 31, 251, request, 200, 0x6414, nil); err != nil {
			return err
		}
		for {
			select {
			case <-stop:
				return nil
			case channel := <-rings:
				err := push(conn, 33, fmt.Sprintf(`<body><AlarmEventList>
<AlarmEvent><channelId>%d</channelId><status>none</status></AlarmEvent>
<AlarmEvent><channelId>%d</channelId><status>visitor</status></AlarmEvent>
</AlarmEventList></body>`, channel, channel))
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func readNVRRequest(conn net.Conn, command uint32, channel uint8) (uint16, error) {
	var header [20]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint32(header[4:8]) != command || header[12] != channel {
		return 0, fmt.Errorf("expected command %d on channel %d", command, channel)
	}
	length := int64(binary.LittleEndian.Uint32(header[8:12]))
	if binary.LittleEndian.Uint16(header[18:20]) == 0x6414 {
		length += 4
	}
	_, err := io.CopyN(io.Discard, conn, length)
	return binary.LittleEndian.Uint16(header[14:16]), err
}

func writeNVRFrame(conn net.Conn, command uint32, channel uint8, sequence, status, class uint16, body []byte) error {
	headerLength := 20
	if class == 0x6414 {
		headerLength += 4
	}
	frame := make([]byte, headerLength+len(body))
	binary.LittleEndian.PutUint32(frame[0:4], 0x0abcdef0)
	binary.LittleEndian.PutUint32(frame[4:8], command)
	binary.LittleEndian.PutUint32(frame[8:12], uint32(len(body)))
	frame[12] = channel
	binary.LittleEndian.PutUint16(frame[14:16], sequence)
	binary.LittleEndian.PutUint16(frame[16:18], status)
	binary.LittleEndian.PutUint16(frame[18:20], class)
	copy(frame[headerLength:], body)
	_, err := conn.Write(frame)
	return err
}
