package main

import "testing"

func TestCommandTopicRemainsDeviceScoped(t *testing.T) {
	cfg := testConfig()
	cfg["device_number"] = "owned-camera"
	filters := commandFilters(cfg)
	for _, topic := range []string{"devices/command/owned-camera/req1", "plugin/hikvision-isecure/devices/command/owned-camera/req2"} {
		if _, err := commandID(topic, filters); err != nil {
			t.Fatal(err)
		}
	}
	for _, topic := range []string{"devices/command/other-camera/req1", "devices/command/response/req1", "plugin/other/devices/command/owned-camera/req1", "devices/command/owned-camera/req/extra"} {
		if _, err := commandID(topic, filters); err == nil {
			t.Fatalf("accepted out-of-scope topic %s", topic)
		}
	}
}
