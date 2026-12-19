/* Cyberdeck Legacy Client - Tier 3 (ES5) */
/* This file must pass the ES5 CI gate - no ES2015+ syntax allowed */

var LegacyClient = (function () {
    "use strict";

    // Configuration
    var CONFIG = {
        eventSourceUrl: "/api/v1/events",
        pollUrl: "/api/v1/poll",
        pollInterval: 5000,
        maxReconnectDelay: 30000,
        eventListMaxItems: 100
    };

    // State
    var state = {
        eventSource: null,
        pollXhr: null,
        reconnectTimer: null,
        reconnectDelay: 1000,
        isConnected: false,
        eventList: document.getElementById("event-list"),
        autoScroll: true
    };

    // DOM element references
    var elements = {
        connectionStatus: document.getElementById("connection-status"),
        statusDot: document.querySelector(".status-dot"),
        statusText: document.querySelector(".status-text"),
        deviceId: document.getElementById("device-id"),
        deviceStatus: document.getElementById("device-status"),
        lastSeen: document.getElementById("last-seen"),
        cpuMetric: document.getElementById("cpu-metric"),
        memoryMetric: document.getElementById("memory-metric"),
        diskMetric: document.getElementById("disk-metric"),
        networkMetric: document.getElementById("network-metric"),
        eventList: document.getElementById("event-list"),
        clearEventsBtn: document.getElementById("clear-events"),
        autoScrollCheckbox: document.getElementById("auto-scroll"),
        pairBtn: document.getElementById("pair-btn"),
        revokeBtn: document.getElementById("revoke-btn")
    };

    // Utility functions
    function setStatus(connected, text) {
        state.isConnected = connected;
        if (elements.statusDot) {
            elements.statusDot.className = "status-dot " + (connected ? "connected" : "disconnected");
        }
        if (elements.statusText) {
            elements.statusText.textContent = text || (connected ? "Connected" : "Disconnected");
        }
    }

    function formatTime(timestamp) {
        var date = new Date(timestamp);
        return date.toLocaleTimeString();
    }

    function formatDate(timestamp) {
        var date = new Date(timestamp);
        return date.toLocaleString();
    }

    function addEvent(type, data) {
        if (!state.eventList) return;

        var item = document.createElement("div");
        item.className = "event-item";

        var timeSpan = document.createElement("span");
        timeSpan.className = "event-time";
        timeSpan.textContent = formatTime(Date.now());

        var typeSpan = document.createElement("span");
        typeSpan.className = "event-type " + type;
        typeSpan.textContent = type.toUpperCase();

        var dataSpan = document.createElement("span");
        dataSpan.className = "event-data";
        dataSpan.textContent = typeof data === "string" ? data : JSON.stringify(data);

        item.appendChild(timeSpan);
        item.appendChild(typeSpan);
        item.appendChild(dataSpan);

        state.eventList.insertBefore(item, state.eventList.firstChild);

        // Limit number of events
        while (state.eventList.children.length > CONFIG.eventListMaxItems) {
            state.eventList.removeChild(state.eventList.lastChild);
        }

        if (state.autoScroll && elements.autoScrollCheckbox && elements.autoScrollCheckbox.checked) {
            state.eventList.scrollTop = 0;
        }
    }

    function clearEvents() {
        if (state.eventList) {
            state.eventList.innerHTML = "";
        }
    }

    function updateDeviceInfo(device) {
        if (elements.deviceId) elements.deviceId.textContent = device.device_id || "—";
        if (elements.deviceStatus) elements.deviceStatus.textContent = device.status || "—";
        if (elements.lastSeen) elements.lastSeen.textContent = device.last_seen ? formatDate(device.last_seen) : "—";
    }

    function updateMetrics(metrics) {
        if (elements.cpuMetric) {
            elements.cpuMetric.textContent = metrics.cpu ? metrics.cpu.toFixed(1) + "%" : "—";
            elements.cpuMetric.className = "metric-value" + (metrics.cpu > 80 ? " critical" : metrics.cpu > 60 ? " warning" : "");
        }
        if (elements.memoryMetric) {
            elements.memoryMetric.textContent = metrics.memory ? metrics.memory.toFixed(1) + "%" : "—";
            elements.memoryMetric.className = "metric-value" + (metrics.memory > 85 ? " critical" : metrics.memory > 70 ? " warning" : "");
        }
        if (elements.diskMetric) {
            elements.diskMetric.textContent = metrics.disk ? metrics.disk.toFixed(1) + "%" : "—";
            elements.diskMetric.className = "metric-value" + (metrics.disk > 90 ? " critical" : metrics.disk > 75 ? " warning" : "");
        }
        if (elements.networkMetric) {
            elements.networkMetric.textContent = metrics.network ? formatBytes(metrics.network) + "/s" : "—";
        }
    }

    function formatBytes(bytes) {
        if (bytes < 1024) return bytes + " B";
        if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + " KB";
        if (bytes < 1024 * 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(1) + " MB";
        return (bytes / (1024 * 1024 * 1024)).toFixed(1) + " GB";
    }

    function handleEnvelope(env) {
        if (!env || !env.type) return;

        switch (env.type) {
            case "hello":
                addEvent("info", "Connected to device " + (env.device_id || "unknown"));
                if (env.device) updateDeviceInfo(env.device);
                break;
            case "state":
                if (env.payload) {
                    updateDeviceInfo(env.payload);
                    if (env.payload.metrics) updateMetrics(env.payload.metrics);
                }
                break;
            case "delta":
                if (env.payload && env.payload.metrics) updateMetrics(env.payload.metrics);
                break;
            case "pairing_request":
                addEvent("warning", "Pairing request from " + (env.payload && env.payload.client_id ? env.payload.client_id : "unknown"));
                if (elements.pairBtn) elements.pairBtn.disabled = false;
                break;
            case "pairing_approved":
                addEvent("info", "Pairing approved");
                if (elements.pairBtn) elements.pairBtn.disabled = true;
                break;
            case "device_revoked":
                addEvent("error", "Device revoked");
                if (elements.revokeBtn) elements.revokeBtn.disabled = true;
                break;
            default:
                addEvent("info", env.type);
        }
    }

    // SSE Connection
    function connectSSE() {
        if (typeof EventSource === "undefined") {
            addEvent("info", "EventSource not supported, falling back to long-poll");
            return false;
        }

        try {
            state.eventSource = new EventSource(CONFIG.eventSourceUrl);
        } catch (e) {
            addEvent("error", "EventSource failed: " + e.message);
            return false;
        }

        state.eventSource.onopen = function () {
            setStatus(true, "Connected (SSE)");
            state.reconnectDelay = 1000;
            addEvent("info", "SSE connection established");
        };

        state.eventSource.onmessage = function (event) {
            try {
                var env = JSON.parse(event.data);
                handleEnvelope(env);
            } catch (e) {
                addEvent("error", "Failed to parse SSE message: " + e.message);
            }
        };

        state.eventSource.onerror = function () {
            setStatus(false, "SSE error, reconnecting...");
            state.eventSource.close();
            state.eventSource = null;
            scheduleReconnect();
        };

        return true;
    }

    // Long-poll fallback
    function connectPoll() {
        if (state.pollXhr) {
            state.pollXhr.abort();
        }

        state.pollXhr = new XMLHttpRequest();
        state.pollXhr.open("GET", CONFIG.pollUrl, true);
        state.pollXhr.timeout = 30000;

        state.pollXhr.onload = function () {
            if (state.pollXhr.status === 200) {
                setStatus(true, "Connected (Long-poll)");
                state.reconnectDelay = 1000;
                try {
                    var response = JSON.parse(state.pollXhr.responseText);
                    if (response && response.events) {
                        for (var i = 0; i < response.events.length; i++) {
                            handleEnvelope(response.events[i]);
                        }
                    }
                } catch (e) {
                    addEvent("error", "Failed to parse poll response: " + e.message);
                }
            } else if (state.pollXhr.status === 401) {
                setStatus(false, "Unauthorized");
                addEvent("error", "Authentication failed");
                return; // Don't reconnect on auth failure
            } else {
                setStatus(false, "Poll error: " + state.pollXhr.status);
            }
            // Schedule next poll
            setTimeout(connectPoll, CONFIG.pollInterval);
        };

        state.pollXhr.onerror = function () {
            setStatus(false, "Poll network error");
            scheduleReconnect();
        };

        state.pollXhr.ontimeout = function () {
            setStatus(false, "Poll timeout");
            // Immediate retry on timeout
            connectPoll();
        };

        state.pollXhr.send();
    }

    function scheduleReconnect() {
        if (state.reconnectTimer) {
            clearTimeout(state.reconnectTimer);
        }
        state.reconnectTimer = setTimeout(function () {
            startConnection();
        }, state.reconnectDelay);
        state.reconnectDelay = Math.min(state.reconnectDelay * 2, CONFIG.maxReconnectDelay);
    }

    function startConnection() {
        // Feature detect SSE
        if (typeof EventSource !== "undefined") {
            var sseWorks = connectSSE();
            if (!sseWorks) {
                connectPoll();
            }
        } else {
            addEvent("info", "EventSource not available, using long-poll");
            connectPoll();
        }
    }

    function disconnect() {
        if (state.reconnectTimer) {
            clearTimeout(state.reconnectTimer);
            state.reconnectTimer = null;
        }
        if (state.eventSource) {
            state.eventSource.close();
            state.eventSource = null;
        }
        if (state.pollXhr) {
            state.pollXhr.abort();
            state.pollXhr = null;
        }
        setStatus(false, "Disconnected");
    }

    // Event handlers
    function initEventHandlers() {
        if (elements.clearEventsBtn) {
            elements.clearEventsBtn.addEventListener("click", clearEvents);
        }

        if (elements.autoScrollCheckbox) {
            elements.autoScrollCheckbox.addEventListener("change", function () {
                state.autoScroll = this.checked;
            });
        }

        if (elements.pairBtn) {
            elements.pairBtn.addEventListener("click", function () {
                // Send pairing approval via POST to admin endpoint
                var xhr = new XMLHttpRequest();
                xhr.open("POST", "/api/v1/admin/pair/approve", true);
                xhr.setRequestHeader("Content-Type", "application/json");
                xhr.onload = function () {
                    if (xhr.status === 200) {
                        addEvent("info", "Pairing approved");
                        elements.pairBtn.disabled = true;
                    } else {
                        addEvent("error", "Failed to approve pairing: " + xhr.status);
                    }
                };
                xhr.send(JSON.stringify({}));
            });
        }

        if (elements.revokeBtn) {
            elements.revokeBtn.addEventListener("click", function () {
                if (!confirm("Revoke this device?")) return;
                var xhr = new XMLHttpRequest();
                xhr.open("POST", "/api/v1/admin/device/revoke", true);
                xhr.setRequestHeader("Content-Type", "application/json");
                xhr.onload = function () {
                    if (xhr.status === 200) {
                        addEvent("info", "Device revoked");
                        elements.revokeBtn.disabled = true;
                    } else {
                        addEvent("error", "Failed to revoke device: " + xhr.status);
                    }
                };
                xhr.send(JSON.stringify({}));
            });
        }
    }

    // Public API
    return {
        init: function () {
            initEventHandlers();
            addEvent("info", "Legacy client initialized");
            startConnection();
        },
        disconnect: disconnect,
        reconnect: startConnection
    };
})();

// Initialize on DOM ready
if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", function () {
        LegacyClient.init();
    });
} else {
    LegacyClient.init();
}