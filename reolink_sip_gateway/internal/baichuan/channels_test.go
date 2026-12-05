package baichuan

import (
	"context"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"
)

const nvrSlotList = `<body><ChannelInfoList version="1.1">
<ChannelInfo><channelId>7</channelId><index>2</index><devName>Haustür</devName><state>connect</state></ChannelInfo>
<ChannelInfo><channelId>1</channelId><index>1</index><devName>Garage</devName><state>connect</state></ChannelInfo>
<ChannelInfo><channelId>2</channelId><state>none</state></ChannelInfo>
</ChannelInfoList></body>`

func TestDiscoverNVRSlotsReceivesListDuringLogin(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	sent := make(chan error, 1)
	go func() {
		conn, err := server.Accept()
		if err != nil {
			sent <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
		sent <- sendNVRSlotList(conn)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	got, err := DiscoverNVRSlots(ctx, Config{Host: server.Addr().String(), Username: "admin", Password: "secret"})
	want := []NVRSlot{{Number: 1, ID: 1, Name: "Garage"}, {Number: 2, ID: 7, Name: "Haustür"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("slots=%+v, err=%v, want=%+v", got, err, want)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
}

func sendNVRSlotList(conn net.Conn) error {
	const nonce = "nvr-slot-nonce"
	key := DeriveAESKey(nonce, "secret")
	for step := 0; step < 2; step++ {
		req, err := readTestRequest(conn)
		if err != nil {
			return err
		}
		if req.Header.MsgID != msgIDLogin || req.Header.ChannelID != hostControlChannel {
			return fmt.Errorf("unexpected login header: %+v", req.Header)
		}
		header := Header{MsgID: msgIDLogin, ChannelID: hostControlChannel, MsgNum: req.Header.MsgNum}
		if step == 0 {
			header.ResponseCode, header.Class = 0xDD02, classModern
			body := []byte("<body><Encryption><nonce>" + nonce + "</nonce></Encryption></body>")
			if err := writeTestResponse(conn, header, nil, body, EncryptionBC, [16]byte{}, false); err != nil {
				return err
			}
		} else {
			// A recorder may push the catalog before the login ACK.
			push := Header{MsgID: msgIDChannelInfo, ChannelID: hostControlChannel, ResponseCode: 200, Class: classModernWithOffset}
			if err := writeTestResponse(conn, push, nil, []byte(nvrSlotList), EncryptionAES, key, true); err != nil {
				return err
			}
			header.ResponseCode, header.Class = 200, classModernWithOffset
			return writeTestResponse(conn, header, nil, nil, EncryptionAES, key, true)
		}
	}
	return nil
}

func TestNVRSlotListRejectsConflictingIDs(t *testing.T) {
	_, err := parseNVRSlots(`<body><ChannelInfoList>
<ChannelInfo><channelId>1</channelId><index>2</index></ChannelInfo>
<ChannelInfo><channelId>7</channelId><index>2</index></ChannelInfo>
</ChannelInfoList></body>`)
	if err == nil {
		t.Fatal("accepted a conflicting channel mapping")
	}
}
