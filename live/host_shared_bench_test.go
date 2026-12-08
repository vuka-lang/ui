package live_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
)

type fanBoard struct {
	ui.SharedLive
	price int
}

func (b *fanBoard) UpdateInt(n int) { b.price = n }
func (b *fanBoard) Render() ui.Node {
	return ui.El("b", []ui.Attr{{Name: "class", Value: "price"}}, ui.Text(itoa(b.price)))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

const fanPages = 1000

// fanOut is a broadcast's cost for fanPages attached pages: the fragment
// renders once, and the one frame goes to each page's queue (here: counted).
func fanOut(b *testing.B, sh *live.Shared, queue bool, msg func(i int) any) {
	var sent, frames int
	q := make(chan []byte, 1)
	fan := func(f live.SharedFrame) {
		frames++
		for range fanPages {
			if queue {
				q <- f.Msg
				sent += len(<-q)
				continue
			}
			sent += len(f.Msg)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sh.Publish([]live.Delivery{live.Message(msg(i))}, fan); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(sent)/float64(frames*fanPages), "frame-B")
}

// bareBridge is a host that does nothing but answer: no copies, no records.
type bareBridge struct{}

func (bareBridge) Mount(_ context.Context, r host.MountRequest) (host.MountResult, error) {
	if r.Component == "Ticker" {
		return host.MountResult{State: map[string]any{"price": float64(1)}}, nil
	}
	return host.MountResult{State: map[string]any{"title": "Prices"}}, nil
}
func (bareBridge) Event(context.Context, host.EventRequest) (host.StateResult, error) {
	return host.StateResult{}, nil
}
func (bareBridge) Info(_ context.Context, r host.InfoRequest) (host.StateResult, error) {
	return host.StateResult{State: map[string]any{"price": r.Data}}, nil
}
func (bareBridge) Unmount(context.Context, host.UnmountRequest) error { return nil }

func BenchmarkSharedFanout(b *testing.B) {
	for _, queue := range []bool{false, true} {
		name := map[bool]string{false: "frame", true: "queued"}[queue]
		b.Run(name+"/go", func(b *testing.B) {
			set := newSet(true)
			for range fanPages {
				sharedPage(set, &links{}, func() ui.Node { return ui.El("main", nil, ui.Component("b", nil, &fanBoard{})) }).Handle(live.ClientMessage{Type: live.Join, V: 2})
			}
			sh, err := set.ForType(reflect.TypeOf(&fanBoard{}))
			if err != nil {
				b.Fatal(err)
			}
			fanOut(b, sh, queue, func(i int) any { return 100 + i%900 })
		})
		b.Run(name+"/host", func(b *testing.B) {
			h := newSharedHost(b, sharedHostApp)
			h.useBridge(b, bareBridge{})
			for range fanPages {
				h.join(b)
			}
			sh, err := h.set.ForKey("host:Ticker")
			if err != nil {
				b.Fatal(err)
			}
			fanOut(b, sh, queue, func(i int) any { return float64(100 + i%900) })
		})
	}
}
