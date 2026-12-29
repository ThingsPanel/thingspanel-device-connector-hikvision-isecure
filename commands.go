package main

import (
	"context"
	"encoding/json"
	"errors"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"strings"
	"time"
)

func commandFilters(cfg map[string]any) []string {
	number := value(cfg, "device_number")
	if number == "" {
		number = deviceNumber(cfg, value(cfg, "camera_index_code"))
	}
	if number == "" || strings.ContainsAny(number, "/+#\x00") {
		return nil
	}
	return []string{"devices/command/" + number + "/+", "plugin/hikvision-isecure/devices/command/" + number + "/+"}
}
func commandID(topic string, filters []string) (string, error) {
	for _, filter := range filters {
		prefix := strings.TrimSuffix(filter, "+")
		if strings.HasPrefix(topic, prefix) {
			id := strings.TrimPrefix(topic, prefix)
			if len(id) > 0 && len(id) <= 128 && !strings.ContainsAny(id, "/+#\x00") {
				return id, nil
			}
		}
	}
	return "", errors.New("command topic is outside device binding")
}
func (h *handler) subscribeCommands(c mqtt.Client, id string, cfg map[string]any) {
	filters := commandFilters(cfg)
	topics := map[string]byte{}
	for _, filter := range filters {
		topics[filter] = 1
	}
	if len(topics) == 0 {
		return
	}
	t := c.SubscribeMultiple(topics, func(client mqtt.Client, message mqtt.Message) {
		if message.Retained() || len(message.Payload()) > 64<<10 {
			return
		}
		requestID, err := commandID(message.Topic(), filters)
		if err != nil {
			return
		}
		payload := append([]byte(nil), message.Payload()...)
		select {
		case h.commandSlots <- struct{}{}:
		default:
			return
		}
		go func() { defer func() { <-h.commandSlots }(); h.executeMQTTCommand(client, id, cfg, requestID, payload) }()
	})
	t.WaitTimeout(5 * time.Second)
}
func (h *handler) executeMQTTCommand(c mqtt.Client, id string, cfg map[string]any, requestID string, body []byte) {
	current, err := h.config(id)
	if err != nil || !sameConfig(current, cfg) {
		return
	}
	var command map[string]any
	if json.Unmarshal(body, &command) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	response, err := h.OnCommand(ctx, sdk.CommandRequest{DeviceID: id, Command: command})
	ack := map[string]any{"device_id": id, "result": 0, "method": value(command, "method"), "message": response.Message, "ts": time.Now().UnixMilli()}
	if err != nil || !response.OK {
		ack["result"] = 1
		ack["message"] = "query failed; verify upstream authorization, parameters and binding"
		ack["errcode"] = "QUERY_FAILED"
	}
	h.mu.RLock()
	valid := sameConfig(h.bound[id], cfg)
	h.mu.RUnlock()
	if !valid {
		return
	}
	raw, _ := json.Marshal(ack)
	t := c.Publish("devices/command/response/"+requestID, 1, false, raw)
	t.WaitTimeout(5 * time.Second)
}
