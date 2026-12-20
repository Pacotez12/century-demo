package service

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/Pacotez12/century-demo/internal/cm"
)

type InventoryItem struct {
	EPC     string    `json:"epc"`
	Antenna int       `json:"antenna"`
	Reads   int       `json:"reads"`
	RSSI    any       `json:"rssi"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Raw     []byte    `json:"raw"`
}

type inventoryKey struct {
	epc      string
	antennna int
}

type Inventory struct {
	subscriber inventorySubscriber
	opMu       sync.Mutex
	mu         sync.Mutex
	items      map[inventoryKey]*InventoryItem
	rssiMax    map[string]float64
	hasRSSI    map[string]bool
	running    bool
	paused     bool
	now        func() time.Time
}

type inventorySubscriber interface {
	StartWithRSSI(cm.ReportCallbackWithRSSI) error
	Stop() error
}

func NewInventory(subscriber *cm.Subscriber) *Inventory {
	if subscriber == nil {
		return NewInventoryWithSubscriber(nil)
	}
	return NewInventoryWithSubscriber(subscriber)
}

func NewInventoryWithSubscriber(subscriber inventorySubscriber) *Inventory {
	return &Inventory{subscriber: subscriber, items: make(map[inventoryKey]*InventoryItem), rssiMax: make(map[string]float64), hasRSSI: make(map[string]bool), now: time.Now}
}

func (i *Inventory) Start() error {
	i.opMu.Lock()
	defer i.opMu.Unlock()
	i.mu.Lock()
	if i.running {
		i.mu.Unlock()
		return errors.New("inventario ya iniciado")
	}
	if i.subscriber == nil {
		i.mu.Unlock()
		return errors.New("inventario sin subscriber configurado")
	}
	i.mu.Unlock()
	if err := i.subscriber.StartWithRSSI(i.RecordWithRSSI); err != nil {
		return err
	}
	i.mu.Lock()
	i.running = true
	i.paused = false
	i.mu.Unlock()
	return nil
}

func (i *Inventory) Stop() error {
	i.opMu.Lock()
	defer i.opMu.Unlock()
	i.mu.Lock()
	if !i.running {
		i.mu.Unlock()
		return nil
	}
	i.running = false
	i.mu.Unlock()
	return i.subscriber.Stop()
}

func (i *Inventory) Running() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.running
}

func (i *Inventory) Paused() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.paused
}

func (i *Inventory) setPaused(paused bool) {
	i.mu.Lock()
	i.paused = paused
	i.mu.Unlock()
}

func (i *Inventory) Record(epc string, antenna int, raw []byte) {
	i.record(epc, antenna, 0, false, raw)
}

func (i *Inventory) RecordWithRSSI(epc string, antenna int, rssi float64, raw []byte) {
	i.record(epc, antenna, rssi, true, raw)
}

func (i *Inventory) record(epc string, antenna int, rssi float64, hasRSSI bool, raw []byte) {
	now := i.now()
	key := inventoryKey{epc: epc, antennna: antenna}
	i.mu.Lock()
	defer i.mu.Unlock()
	if hasRSSI && (!i.hasRSSI[epc] || rssi > i.rssiMax[epc]) {
		i.rssiMax[epc] = rssi
		i.hasRSSI[epc] = true
		for key, item := range i.items {
			if key.epc == epc {
				item.RSSI = rssi
			}
		}
	}
	if item := i.items[key]; item != nil {
		item.Reads++
		item.Last = now
		if i.hasRSSI[epc] {
			item.RSSI = i.rssiMax[epc]
		}
		item.Raw = append(item.Raw[:0], raw...)
		return
	}
	i.items[key] = &InventoryItem{
		EPC: epc, Antenna: antenna, Reads: 1, RSSI: func() any {
			if i.hasRSSI[epc] {
				return i.rssiMax[epc]
			}
			return nil
		}(), First: now, Last: now,
		Raw: append([]byte(nil), raw...),
	}
}

func (i *Inventory) List() []InventoryItem {
	i.mu.Lock()
	defer i.mu.Unlock()
	items := make([]InventoryItem, 0, len(i.items))
	for _, item := range i.items {
		copy := *item
		copy.Raw = append([]byte(nil), item.Raw...)
		items = append(items, copy)
	}
	sort.Slice(items, func(a, b int) bool {
		if items[a].EPC == items[b].EPC {
			return items[a].Antenna < items[b].Antenna
		}
		return items[a].EPC < items[b].EPC
	})
	return items
}

func (i *Inventory) Clear() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.items = make(map[inventoryKey]*InventoryItem)
	i.rssiMax = make(map[string]float64)
	i.hasRSSI = make(map[string]bool)
}
