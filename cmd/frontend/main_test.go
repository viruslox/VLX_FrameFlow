package main

import (
	"strings"
	"testing"

	"github.com/viruslox/vlx_frameflow/internal/network"
)

func TestRenderPeerSelectorHTML(t *testing.T) {
	peers := []network.MlvpnPeer{
		{Name: "unit-01", Slot: 0, ClientTunIP: "10.1.10.2"},
		{Name: "unit-02", Slot: 1, ClientTunIP: "10.1.11.2"},
	}
	htmlOut := renderPeerSelectorHTML(peers)
	if !strings.Contains(htmlOut, `href="/unit-01/"`) || !strings.Contains(htmlOut, `href="/unit-02/"`) {
		t.Fatalf("expected links to both configured peers, got:\n%s", htmlOut)
	}
	if !strings.Contains(htmlOut, "Slot 0 · 10.1.10.2") || !strings.Contains(htmlOut, "Slot 1 · 10.1.11.2") {
		t.Fatalf("expected slot and tunnel IP metadata in peer selector HTML, got:\n%s", htmlOut)
	}
}
