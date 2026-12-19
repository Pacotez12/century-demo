package service

import (
	"bytes"
	"testing"
	"time"
)

func TestInventoryGroupsReadsByEPCAndAntenna(t *testing.T) {
	inv := NewInventory(nil)
	first := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	inv.now = func() time.Time { return first }
	inv.Record("3000AA", 2, []byte{1})
	inv.now = func() time.Time { return first.Add(time.Second) }
	inv.Record("3000AA", 2, []byte{2})
	inv.Record("3000AA", 1, []byte{3})

	items := inv.List()
	if len(items) != 2 {
		t.Fatalf("List() returned %d items, want 2", len(items))
	}
	if items[0].EPC != "3000AA" || items[0].Antenna != 1 || items[1].Antenna != 2 {
		t.Fatalf("unexpected order/items: %#v", items)
	}
	item := items[1]
	if item.Reads != 2 || !item.First.Equal(first) || !item.Last.Equal(first.Add(time.Second)) || !bytes.Equal(item.Raw, []byte{2}) {
		t.Fatalf("unexpected aggregate: %#v", item)
	}
	inv.Clear()
	if got := inv.List(); len(got) != 0 {
		t.Fatalf("List() after Clear() = %#v", got)
	}
}

func TestInventoryReportsMaximumRSSIForEPC(t *testing.T) {
	inv := NewInventory(nil)
	inv.RecordWithRSSI("E280", 1, -55.0, []byte{1})
	inv.RecordWithRSSI("E280", 1, -41.9, []byte{2})
	inv.RecordWithRSSI("E280", 2, -50.0, []byte{3})

	items := inv.List()
	if len(items) != 2 {
		t.Fatalf("List() returned %d items, want 2", len(items))
	}
	for _, item := range items {
		if item.RSSI != -41.9 {
			t.Fatalf("item RSSI = %#v, want -41.9: %#v", item.RSSI, item)
		}
	}
}
