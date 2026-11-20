package main

import (
	"encoding/asn1"
	"testing"
)

func TestRDCleanPathSuccessResponseEncodes(t *testing.T) {
	want := rdcpPDU{
		Version:    rdcpVersion,
		X224:       []byte{3, 0, 0, 11, 6, 0xd0, 0, 0, 0, 0, 0},
		CertChain:  [][]byte{{1, 2, 3}},
		ServerAddr: "127.0.0.1",
	}
	encoded, err := asn1.Marshal(want)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var got rdcpPDU
	rest, err := asn1.Unmarshal(encoded, &got)
	if err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(rest) != 0 {
		t.Fatalf("unmarshal left %d trailing bytes", len(rest))
	}
	if got.Version != want.Version || string(got.X224) != string(want.X224) || got.ServerAddr != want.ServerAddr {
		t.Fatalf("round-trip response mismatch: got %#v, want %#v", got, want)
	}
	if len(got.CertChain) != 1 || string(got.CertChain[0]) != string(want.CertChain[0]) {
		t.Fatalf("round-trip certificate chain mismatch: got %#v, want %#v", got.CertChain, want.CertChain)
	}
}

func TestRDCleanPathErrorResponseEncodes(t *testing.T) {
	encoded, err := asn1.Marshal(rdcpPDU{Version: rdcpVersion, Error: rdcpErr{Code: 1, HTTP: 502}})
	if err != nil {
		t.Fatalf("marshal error response: %v", err)
	}
	var got rdcpPDU
	if _, err := asn1.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if got.Error.Code != 1 || got.Error.HTTP != 502 {
		t.Fatalf("got error response %#v, want code 1 and HTTP 502", got.Error)
	}
}
