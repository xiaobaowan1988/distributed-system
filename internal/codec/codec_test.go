package codec

import (
	"encoding/json"
	"testing"
)

type v1 struct {
	Account string `json:"account"`
	Amount  int64  `json:"amount"`
}

type v2 struct {
	Account string `json:"account"`
	Amount  int64  `json:"amount"`
	Memo    string `json:"memo,omitempty"`
}

func TestKeepsUnknownFields(t *testing.T) {
	data, _ := json.Marshal(v2{Account: "a", Amount: 1, Memo: "rent"})
	var old v1
	unk, err := Decode(data, &old)
	if err != nil {
		t.Fatal(err)
	}
	old.Amount = 2 // an old node changes the record
	out, err := Encode(old, unk)
	if err != nil {
		t.Fatal(err)
	}
	var back v2
	json.Unmarshal(out, &back)
	if back.Memo != "rent" || back.Amount != 2 {
		t.Fatalf("got %+v from %s", back, out)
	}
	// Old data decodes in the new type with the default.
	data, _ = json.Marshal(v1{Account: "a", Amount: 1})
	var nw v2
	if _, err := Decode(data, &nw); err != nil || nw.Memo != "" || nw.Amount != 1 {
		t.Fatalf("%+v %v", nw, err)
	}
}
