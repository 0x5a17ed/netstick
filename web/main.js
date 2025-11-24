const statusEl = document.getElementById('status');
const gamepadsEl = document.getElementById('gamepads');
const logEl = document.getElementById('log');

const state = {
    wsConn: null,
    peerConn: null,
    dataChannel: null,
    gamepads: new Map(),
    previousStates: new Map(),
    animationFrameId: null,
    pendingRegistrations: [],
};

const AXIS_THRESHOLD = 0.01;

function formatTimestamp(date = new Date()) {
    const hh   = String(date.getHours()).padStart(2, "0");
    const mm   = String(date.getMinutes()).padStart(2, "0");
    const ss   = String(date.getSeconds()).padStart(2, "0");
    const nnn  = String(date.getMilliseconds()).padStart(3, "0");

    return `${hh}:${mm}:${ss}.${nnn}`;
}

function log(message) {
    console.log(message);
    const entry = document.createElement('div');
    entry.className = 'log-entry';
    entry.textContent = `[${formatTimestamp()}] ${message}`;
    logEl.insertBefore(entry, logEl.firstChild);
}

function updateStatus(message, className = '') {
    statusEl.textContent = message;
    statusEl.className = className;
    log(message);
}

function updateGamepadDisplay() {
    gamepadsEl.innerHTML = '';

    if (state.gamepads.size === 0) {
        gamepadsEl.innerHTML = '<p style="color: #999;">No gamepads connected. Connect a gamepad to begin.</p>';
        return;
    }

    state.gamepads.forEach((gamepad, index) => {
        const div = document.createElement('div');
        div.className = 'gamepad';
        div.innerHTML = `
                <strong>Gamepad ${index}</strong><br>
                Buttons: ${gamepad.buttons} | Axes: ${gamepad.axes}<br>
                ${gamepad.id ? `<span class="gamepad-id">ID: ${gamepad.id}</span>` : '<span style="color: #999;">Registering...</span>'}
            `;
        gamepadsEl.appendChild(div);
    });
}

function initWebSocket() {
    const ws = new WebSocket('ws://' + window.location.host + '/ws');
    state.wsConn = ws;

    ws.onopen = () => {
        log("WebSocket connected");
        updateStatus("Requesting WebRTC offer from server via WebSocket connection ...");
        ws.send(JSON.stringify({ type: "syn", data: null }));
    };

    ws.onmessage = async (e) => {
        const msg = JSON.parse(e.data);
        await handleWebSocketMessage(msg);
    };

    ws.onerror = (error) => {
        updateStatus("WebSocket error", "error");
        log(`WebSocket error: ${error}`);
    };

    ws.onclose = () => {
        updateStatus("WebSocket disconnected", "error");
    };
}

async function handleWebSocketMessage(msg) {
    if (msg.type !== "sak") {
        return;
    }

    log("Received WebRTC offer from server");
    updateStatus("Processing WebRTC offer...");

    try {
        await processOffer(msg.data);
    } catch (err) {
        updateStatus(`WebRTC error: ${err.message}`, "error");
        log(`Error processing offer: ${err}`);
    }
}

async function processOffer(sdp) {
    const pc = new RTCPeerConnection();
    state.peerConn = pc;

    pc.ondatachannel = (event) => {
        handleDataChannel(event.channel);
    };

    pc.onicecandidate = (e) => {
        if (e.candidate) {
            log(`ICE candidate: ${e.candidate.type}`);
        }
    };

    const offer = new RTCSessionDescription({
        type: "offer",
        sdp: sdp,
    });

    await pc.setRemoteDescription(offer);
    log("Remote description set");

    const answer = await pc.createAnswer();
    await pc.setLocalDescription(answer);
    log("Local description set");

    state.wsConn.send(JSON.stringify({
        type: "akk",
        data: answer.sdp,
    }));

    log("Answer sent to server");
    updateStatus("WebRTC handshake complete, waiting for data channel...");
}

function handleDataChannel(dc) {
    state.dataChannel = dc;
    log(`Data channel received: ${dc.label}`);

    dc.onopen = () => {
        log("Data channel opened");
        updateStatus("Connected and ready", "connected");
        startGamepadMonitoring();
    };

    dc.onmessage = (event) => {
        try {
            let data = event.data;

            // Convert binary data to string if needed
            if (data instanceof ArrayBuffer) {
                data = new TextDecoder().decode(data);
            } else if (data instanceof Blob) {
                // For Blob, we need async handling
                data.text().then(text => {
                    const msg = JSON.parse(text);
                    handleDataChannelMessage(msg);
                });
                return;
            }

            const msg = JSON.parse(data);
            handleDataChannelMessage(msg);
        } catch (err) {
            log(`Error parsing data channel message: ${err}`);  // Fixed: was log` instead of log(
        }
    };

    dc.onerror = (error) => {
        log(`Data channel error: ${error}`);
    };

    dc.onclose = () => {
        log("Data channel closed");
        updateStatus("Data channel closed", "error");
        stopInputLoop();
    };
}

function handleDataChannelMessage(msg) {
    if (msg.type === "gp.ack") {
        const { id } = msg.data;

        const index = state.pendingRegistrations.shift();

        if (index === undefined) {
            log("Received registration but no pending gamepad");
            return;
        }

        if (!state.gamepads.has(index)) {
            log(`Gamepad ${index} was disconnected before registration completed`);
            return;
        }

        const gamepad = state.gamepads.get(index);
        gamepad.id = id;
        state.gamepads.set(index, gamepad);

        log(`Gamepad ${index} registered with ID: ${id}`);
        updateGamepadDisplay();
    }
}

function startGamepadMonitoring() {
    window.addEventListener('gamepadconnected', handleGamepadConnected);
    window.addEventListener('gamepaddisconnected', handleGamepadDisconnected);
    log("Gamepad monitoring started");
    startInputLoop();
}

function startInputLoop() {
    if (state.animationFrameId !== null) {
        return;
    }

    function loop() {
        pollGamepads();
        state.animationFrameId = requestAnimationFrame(loop);
    }

    state.animationFrameId = requestAnimationFrame(loop);
}

function stopInputLoop() {
    if (state.animationFrameId === null) {
        return;
    }

    cancelAnimationFrame(state.animationFrameId);
    state.animationFrameId = null;
}

function pollGamepads() {
    if (!state.dataChannel || state.dataChannel.readyState !== 'open') {
        return;
    }

    const gamepads = navigator.getGamepads();

    for (const gp of gamepads) {
        if (!gp) {
            continue;
        }

        const gamepadInfo = state.gamepads.get(gp.index);
        if (!gamepadInfo || !gamepadInfo.id) {
            continue;
        }

        const diff = computeGamepadDiff(gp);
        if (diff) {
            sendGamepadUpdate(gamepadInfo.id, diff);
        }
    }
}

function computeGamepadDiff(gp) {
    const previousState = state.previousStates.get(gp.index);

    if (!previousState) {
        const initialState = captureGamepadState(gp);
        state.previousStates.set(gp.index, initialState);
        return null;
    }

    const buttonChanges = [];
    const axisChanges = [];

    for (let i = 0; i < gp.buttons.length; i++) {
        const currentPressed = gp.buttons[i].pressed;
        const previousPressed = previousState.buttons[i];

        if (currentPressed !== previousPressed) {
            buttonChanges.push({
                index: i,
                pressed: currentPressed,
            });
        }
    }

    for (let i = 0; i < gp.axes.length; i++) {
        const currentValue = gp.axes[i];
        const previousValue = previousState.axes[i];

        if (Math.abs(currentValue - previousValue) > AXIS_THRESHOLD) {
            axisChanges.push({
                index: i,
                value: currentValue,
            });
        }
    }

    if (buttonChanges.length === 0 && axisChanges.length === 0) {
        return null;
    }

    updatePreviousState(gp, buttonChanges, axisChanges);

    return {
        buttons: buttonChanges,
        axes: axisChanges,
    };
}

function captureGamepadState(gp) {
    return {
        buttons: Array.from(gp.buttons, btn => btn.pressed),
        axes: Array.from(gp.axes),
    };
}

function updatePreviousState(gp, buttonChanges, axisChanges) {
    const previousState = state.previousStates.get(gp.index);

    for (const change of buttonChanges) {
        previousState.buttons[change.index] = change.pressed;
    }

    for (const change of axisChanges) {
        previousState.axes[change.index] = change.value;
    }
}

function sendGamepadUpdate(id, diff) {
    const msg = {
        type: "gp.upd",
        data: {
            id: id,
            buttons: diff.buttons,
            axes: diff.axes,
        },
    };

    try {
        state.dataChannel.send(JSON.stringify(msg));
    } catch (err) {
        log(`Error sending gamepad update: ${err}`);
    }
}

function handleGamepadConnected(e) {
    const gp = e.gamepad;
    log(`Gamepad connected: index=${gp.index}, buttons=${gp.buttons.length}, axes=${gp.axes.length}`);

    if (gp.id.includes("webrtc")) {
        log("Skipping built-in WebRTC gamepad");
        return;
    }

    state.gamepads.set(gp.index, {
        buttons: gp.buttons.length,
        axes: gp.axes.length,
        id: null,
    });

    updateGamepadDisplay();

    if (!state.dataChannel || state.dataChannel.readyState !== 'open') {
        log("Data channel not ready, gamepad will be registered when channel opens");
        return;
    }

    // Track that this index is pending registration
    state.pendingRegistrations.push(gp.index);

    sendGamepadConnected(gp.buttons.length, gp.axes.length, gp.id);
}

function handleGamepadDisconnected(e) {
    const gp = e.gamepad;
    log(`Gamepad disconnected: index=${gp.index}`);

    // Remove from pending queue if it was waiting
    const queueIndex = state.pendingRegistrations.indexOf(gp.index);
    if (queueIndex !== -1) {
        state.pendingRegistrations.splice(queueIndex, 1);
        log(`Removed gamepad ${gp.index} from pending queue`);
    }

    state.gamepads.delete(gp.index);
    state.previousStates.delete(gp.index);

    if (state.gamepads.size === 0) {
        stopInputLoop();
    }

    updateGamepadDisplay();
}

function sendGamepadConnected(buttons, axes, name) {
    const msg = {
        type: "gp.new",
        data: {
            name: name,
            buttons: buttons,
            axes: axes,
        },
    };

    state.dataChannel.send(JSON.stringify(msg));
    log(`Sent gamepad_connected for index ${index}`);
}

updateGamepadDisplay();
initWebSocket();
