# Netstick - WebRTC Gamepad Bridge

A WebRTC-based HTTP service for transmitting gamepad input over the network to create virtual gamepad devices using uinput.


## Features

- WebRTC data channel communication for low-latency input transmission
- Multiple gamepads supported
- Automatic gamepad detection and registration
- Virtual gamepad device creation via uinput
- Efficient diff-based input transmission
- `requestAnimationFrame` polling at display refresh rate aiming for lowers latency possible
- Only sends button and axis changes, not full state, reducing bandwidth requirements


## Architecture

### WebRTC Connection Flow

1. **Client connects** via WebSocket to the server
2. **Client requests** a WebRTC offer
3. **Server creates** a peer connection and data channel, generates offer
4. **Server sends** the offer with complete ICE candidates to the client
5. **Client processes** the offer and creates an answer
6. **Client sends** answer back to server
7. **Connection established** - data channel opens


### Gamepad Registration Flow

The registration flow is triggered when a new gamepad is detected. A gamepad is detected by the browser when it is connected to the system and a button is pressed. Browsers require user interaction with the gamepad to avoid fingerprinting.

1. **Browser detects** gamepad connection via `gamepadconnected` event
2. **Client sends** gamepad info (index, button count, axis count) via data channel:
   ```json
   {
     "type": "gamepad_connected",
     "data": {
       "name": "gamepad",
       "buttons": 17,
       "axes": 4
     }
   }
   ```

3. **Server generates** ULID for the gamepad
4. **Server creates** virtual uinput gamepad device
5. **Server responds** with registration confirmation:
   ```json
   {
     "type": "gamepad_registered",
     "data": {
       "id": "01JFQR8XYZ9ABCDEFGHIJKLMNO"
     }
   }
   ```

6. **Client stores** the mapping of gamepad index to server-assigned ID
7. **Input loop starts** via requestAnimationFrame
8. **Every frame** (60Hz):
    - Poll all registered gamepads
    - Compare the current state to the previous state of the gamepad
    - Build delta of changes in button and axis states
    - Send only changes via the webrtc data channel
    - Server applies changes to uinput device


## Message Types

### WebSocket Messages

- `syn` - Client requests WebRTC offer
- `sak` - Server sends WebRTC offer SDP
- `akk` - Client sends WebRTC answer SDP

### Data Channel Messages

- `gp.new` - Client notifies server of new gamepad
- `gp.ack` - Server confirms registration with ULID
- `gp.upd` - Diff-based input state changes from client


## Running

### Device Permissions

The server requires access to the `uinput` device to create virtual gamepads. On Linux, this can be granted by running:

```bash
sudo setfacl -m u:$USER:rw /dev/uinput
```


### Firewall Rules

The server needs to be accessible from the browser. By Default the server listens on port 8080. Additionally, the server needs to be reachable from the browser via WebRTC. For this reason, the following ports need to be opened: `8000–8100/tcp,udp`



### Running the Server

```bash
go run main.go
```


### Opening the Website

Navigate to `http://localhost:8080` and connect a gamepad to see the registration flow.


## Future Work

- [ ] Add gamepad disconnection notification to server
- [ ] Support trigger analog values (L2/R2) beyond simple pressed state
- [ ] Add configurable button mappings
- [ ] Make the digital hat work somehow
- [ ] Implement reconnection logic with persistent IDs
- [ ] Add input statistics and monitoring
- [ ] Support haptic feedback (rumble) from server to client
- [ ] Add latency measurement and display
- [ ] Allow Website and device touch screen to be used as a virtual gamepad
