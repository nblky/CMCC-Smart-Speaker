// SPDX-License-Identifier: GPL-2.0-only
package queueowner

import (
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const transport = "urn:schemas-upnp-org:service:AVTransport:1"

type response struct {
	Current  string `xml:"Body>GetMediaInfoResponse>CurrentURI"`
	Next     string `xml:"Body>GetMediaInfoResponse>NextURI"`
	NextMeta string `xml:"Body>GetMediaInfoResponse>NextURIMetaData"`
	Fault    int    `xml:"Body>Fault>detail>UPnPError>errorCode"`
}

type controller struct {
	url    string
	client *http.Client
}

func (c controller) call(t *testing.T, action, fields string, wantFault int) response {
	t.Helper()
	body := fmt.Sprintf(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%s xmlns:u="%s"><InstanceID>0</InstanceID>%s</u:%s></s:Body></s:Envelope>`, action, transport, fields, action)
	req, err := http.NewRequest("POST", c.url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/xml")
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, transport, action))
	res, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var reply response
	if err := xml.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	wantStatus := http.StatusOK
	if wantFault != 0 {
		wantStatus = http.StatusInternalServerError
	}
	if res.StatusCode != wantStatus || reply.Fault != wantFault {
		t.Fatalf("%s returned HTTP %d, UPnP fault %d (want %d, %d)", action, res.StatusCode, reply.Fault, wantStatus, wantFault)
	}
	return reply
}

// Use an idle receiver. The test selects synthetic track addresses without starting playback.
func TestQueueAfterControllerHandoff(t *testing.T) {
	target := os.Getenv("SL1_TEST_RENDERER")
	if target == "" {
		t.Skip("set SL1_TEST_RENDERER, SL1_TEST_PEER_A and SL1_TEST_PEER_B for an idle test receiver")
	}
	newPeer := func(address string) controller {
		ip := net.ParseIP(address)
		if ip.To4() == nil {
			t.Fatalf("expected a local IPv4 address, got %q", address)
		}
		dialer := &net.Dialer{LocalAddr: &net.TCPAddr{IP: ip}}
		client := &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext}, Timeout: 5 * time.Second}
		t.Cleanup(client.CloseIdleConnections)
		return controller{url: "http://" + target + "/upnp/control/rendertransport1", client: client}
	}
	a := newPeer(os.Getenv("SL1_TEST_PEER_A"))
	b := newPeer(os.Getenv("SL1_TEST_PEER_B"))
	if a.call(t, "GetMediaInfo", "", 0).Current != "" {
		t.Fatal("receiver already has a current track")
	}
	base := fmt.Sprintf("http://127.0.0.1/sl1-queue-test/%d/", time.Now().UnixNano())
	selectTrack := func(c controller, uri string) {
		t.Helper()
		c.call(t, "SetAVTransportURI", "<CurrentURI>"+uri+"</CurrentURI><CurrentURIMetaData/>", 0)
	}
	queue := func(c controller, uri, meta string, wantFault int) {
		t.Helper()
		c.call(t, "SetNextAVTransportURI", "<NextURI>"+uri+"</NextURI><NextURIMetaData>"+meta+"</NextURIMetaData>", wantFault)
	}
	check := func(current, next, meta string) {
		t.Helper()
		info := b.call(t, "GetMediaInfo", "", 0)
		if info.Current != current || info.Next != next || info.NextMeta != meta {
			t.Fatalf("unexpected current track or queue: got %+v", info)
		}
	}
	t.Cleanup(func() {
		if strings.HasPrefix(b.call(t, "GetMediaInfo", "", 0).Current, base) {
			selectTrack(b, "")
		}
	})
	selectTrack(a, base+"a")
	queue(a, base+"a-next", "A", 0)
	selectTrack(b, base+"b")
	check(base+"b", "", "")
	queue(b, base+"b-next", "B", 0)
	queue(a, base+"late", "old", 701)
	check(base+"b", base+"b-next", "B")
	queue(a, "", "", 701)
	check(base+"b", base+"b-next", "B")
	queue(b, "", "", 0)
	check(base+"b", "", "")
	selectTrack(a, base+"a-again")
	queue(a, base+"new-next", "A2", 0)
	queue(b, "", "", 701)
	check(base+"a-again", base+"new-next", "A2")
}
