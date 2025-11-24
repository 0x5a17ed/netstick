// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2025 Arthur `0x5a17ed` Skowronek
//
// Use of this source code is governed by the
// GNU Affero General Public License v3.0 or later
// license that can be found in the LICENSE file.

package main

import (
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/bendahl/uinput"
	"github.com/coder/websocket"
	"github.com/oklog/ulid/v2"
	"github.com/pion/webrtc/v4"
)

//go:embed web/*
var webRoot embed.FS

var webrtcAPI *webrtc.API

var Clients struct {
	mu sync.Mutex
	m  map[*Client]struct{}
}

type Message struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type GamepadInfo struct {
	Name    string `json:"name"`
	Buttons int    `json:"buttons"`
	Axes    int    `json:"axes"`
}

type GamepadRegistration struct {
	ID string `json:"id"`
}

type ButtonChange struct {
	Index   int  `json:"index"`
	Pressed bool `json:"pressed"`
}

type AxisChange struct {
	Index int     `json:"index"`
	Value float64 `json:"value"`
}

type GamepadUpdate struct {
	ID      string         `json:"id"`
	Buttons []ButtonChange `json:"buttons"`
	Axes    []AxisChange   `json:"axes"`
}

func buttonIndexToButton(idx int) int {
	buttons := []int{
		uinput.ButtonSouth,
		uinput.ButtonEast,
		uinput.ButtonWest,
		uinput.ButtonNorth,
		uinput.ButtonTriggerLeft,
		uinput.ButtonTriggerRight,
		uinput.ButtonSelect,
		uinput.ButtonStart,
		uinput.ButtonThumbLeft,
		uinput.ButtonThumbRight,
		uinput.ButtonDpadUp,
		uinput.ButtonDpadDown,
		uinput.ButtonDpadLeft,
		uinput.ButtonDpadRight,
		uinput.ButtonMode,
	}

	if idx >= len(buttons) {
		return 0
	}

	return buttons[idx]
}

type Client struct {
	conn       *websocket.Conn
	pc         *webrtc.PeerConnection
	dc         *webrtc.DataChannel
	r          *http.Request
	gamepadMap map[int]string
	devices    map[string]uinput.Gamepad
}

func (cl *Client) handleRequest() error {
	pc, err := webrtcAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return fmt.Errorf("create peer connection: %w", err)
	}
	cl.pc = pc

	dc, err := pc.CreateDataChannel("gamepad", &webrtc.DataChannelInit{
		Ordered: func() *bool { b := true; return &b }(),
	})
	if err != nil {
		return fmt.Errorf("data channel creation: %w", err)
	}
	cl.dc = dc

	dc.OnOpen(func() {
		log.Println("data channel opened")
	})

	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if err := cl.handleDataChannelMessage(msg.Data); err != nil {
			log.Println("data channel message error:", err)
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return fmt.Errorf("create offer: %w", err)
	}

	if err := pc.SetLocalDescription(offer); err != nil {
		return fmt.Errorf("set local description: %w", err)
	}

	gatherComplete := webrtc.GatheringCompletePromise(pc)
	<-gatherComplete

	resp, _ := json.Marshal(pc.LocalDescription().SDP)
	msgBytes, _ := json.Marshal(Message{Type: "sak", Data: resp})

	if err := cl.conn.Write(cl.r.Context(), websocket.MessageText, msgBytes); err != nil {
		return fmt.Errorf("write offer: %w", err)
	}

	return nil
}

func (cl *Client) handleAnswer(data json.RawMessage) error {
	if cl.pc == nil {
		return fmt.Errorf("no peer connection")
	}

	var sdp string
	if err := json.Unmarshal(data, &sdp); err != nil {
		return fmt.Errorf("unmarshal answer SDP: %w", err)
	}

	answer := webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  sdp,
	}

	if err := cl.pc.SetRemoteDescription(answer); err != nil {
		return fmt.Errorf("set remote description: %w", err)
	}

	log.Println("answer processed successfully")
	return nil
}

func (cl *Client) handleDataChannelMessage(data []byte) error {
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		return fmt.Errorf("unmarshal data channel message: %w", err)
	}

	switch msg.Type {
	case "gp.new":
		return cl.handleGamepadConnected(msg.Data)
	case "gp.upd":
		return cl.handleGamepadUpdate(msg.Data)
	default:
		return fmt.Errorf("unknown message type: %s", msg.Type)
	}
}

func (cl *Client) handleGamepadConnected(data json.RawMessage) error {
	var info GamepadInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return fmt.Errorf("unmarshal gamepad info: %w", err)
	}

	id := generateGamepadID()

	log.Printf("gamepad connected: id=%s buttons=%d axes=%d name=%q\n",
		id, info.Buttons, info.Axes, info.Name)

	gp, err := uinput.CreateGamepad(
		"/dev/uinput",
		[]byte(fmt.Sprintf("%s webrtc (id:...%s)", info.Name, id[len(id)-6:])),
		0xF055,
		0x0119,
	)
	if err != nil {
		return fmt.Errorf("create gamepad device: %w", err)
	}

	cl.devices[id] = gp

	reg := GamepadRegistration{
		ID: id,
	}

	regData, err := json.Marshal(reg)
	if err != nil {
		return fmt.Errorf("marshal registration: %w", err)
	}

	response := Message{
		Type: "gp.ack",
		Data: regData,
	}

	responseBytes, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("marshal response: %w", err)
	}

	if err := cl.dc.Send(responseBytes); err != nil {
		return fmt.Errorf("send registration response: %w", err)
	}

	return nil
}

func (cl *Client) handleGamepadUpdate(data json.RawMessage) error {
	var update GamepadUpdate
	if err := json.Unmarshal(data, &update); err != nil {
		return fmt.Errorf("unmarshal gamepad update: %w", err)
	}

	if update.ID == "" {
		return fmt.Errorf("missing gamepad ID")
	}

	gp, exists := cl.devices[update.ID]
	if !exists {
		return fmt.Errorf("no device for gamepad: %s", update.ID)
	}

	if err := applyButtonChanges(gp, update.Buttons); err != nil {
		return fmt.Errorf("apply button changes: %w", err)
	}

	if err := applyAxisChanges(gp, update.Axes); err != nil {
		return fmt.Errorf("apply axis changes: %w", err)
	}

	return nil
}

func generateGamepadID() string {
	entropy := ulid.Monotonic(rand.Reader, 0)
	return ulid.MustNew(ulid.Timestamp(time.Now()), entropy).String()
}

func applyButtonChanges(gp uinput.Gamepad, changes []ButtonChange) error {
	for _, change := range changes {
		btn := buttonIndexToButton(change.Index)
		if btn == 0 {
			continue
		}

		var err error
		if change.Pressed {
			err = gp.ButtonDown(btn)
		} else {
			err = gp.ButtonUp(btn)
		}

		if err != nil {
			return fmt.Errorf("button %d: %w", change.Index, err)
		}
	}

	return nil
}

func applyAxisChanges(gp uinput.Gamepad, changes []AxisChange) error {
	for _, change := range changes {
		var err error

		switch change.Index {
		case 0:
			err = gp.LeftStickMoveX(float32(change.Value))
		case 1:
			err = gp.LeftStickMoveY(float32(change.Value))
		case 2:
			err = gp.RightStickMoveX(float32(change.Value))
		case 3:
			err = gp.RightStickMoveY(float32(change.Value))
		}

		if err != nil {
			return fmt.Errorf("axis %d: %w", change.Index, err)
		}
	}

	return nil
}

func handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		log.Println("WebSocket accept error:", err)
		return
	}
	defer func() { _ = conn.Close(websocket.StatusInternalError, "") }()

	client := &Client{
		conn:       conn,
		r:          r,
		gamepadMap: make(map[int]string),
		devices:    make(map[string]uinput.Gamepad),
	}

	Clients.mu.Lock()
	Clients.m[client] = struct{}{}
	Clients.mu.Unlock()

	defer func() {
		Clients.mu.Lock()
		delete(Clients.m, client)
		Clients.mu.Unlock()

		for _, gp := range client.devices {
			if gp != nil {
				gp.Close()
			}
		}
	}()

	log.Println("client connected:", r.RemoteAddr)

	for {
		_, data, err := conn.Read(r.Context())
		if err != nil {
			break
		}

		var msg Message
		if err := json.Unmarshal(data, &msg); err != nil {
			log.Println("JSON unmarshal error:", err)
			continue
		}

		switch msg.Type {
		case "syn":
			if err := client.handleRequest(); err != nil {
				log.Println("request error:", err)
			}
		case "akk":
			if err := client.handleAnswer(msg.Data); err != nil {
				log.Println("answer error:", err)
			}
		}
	}
}

func run() error {
	var settingEngine webrtc.SettingEngine
	err := settingEngine.SetEphemeralUDPPortRange(8000, 8100)
	if err != nil {
		return fmt.Errorf("set port range: %w", err)
	}
	webrtcAPI = webrtc.NewAPI(webrtc.WithSettingEngine(settingEngine))

	Clients.m = make(map[*Client]struct{})

	sub, err := fs.Sub(webRoot, "web")
	if err != nil {
		return fmt.Errorf("fs.Sub: %w", err)
	}

	http.Handle("/", http.FileServerFS(sub))
	http.HandleFunc("/ws", handleWebSocket)

	fmt.Println("Server running on http://localhost:8080")

	return http.ListenAndServe(":8080", nil)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
