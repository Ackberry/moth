package web

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/packet"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

// headLayout measures the Report packet heading row and a per-field Copy button
// on the real case page.
type headLayout struct {
	H2Top, H2Bottom, BtnTop, BtnBottom float64
	BtnRight, HeadRight                float64
	BtnWidth, HeadWidth, FieldBtnWidth float64
	H2Margin, Align                    string
}

func TestPacketHeadingSharesARowWithCopy(t *testing.T) {
	mode := os.Getenv("MOTH_TEST_BROWSER")
	if mode == "" {
		t.Skip("set MOTH_TEST_BROWSER=headed or headless to exercise Chrome")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &cases.Case{
		ID: "layout-case", Agency: routing.AgencyTECO, Status: cases.StatusReady,
		Packet: packet.Build(packet.Input{
			InboxEmail: "agent@example.test",
			Decision:   routing.Decision{Agency: routing.AgencyTECO, PoleID: "2714845261", Location: "Fowler and 51st"},
		}),
	}
	if err := st.Put(c); err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(signIn(t, s, h))
	defer srv.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", mode == "headless"))
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	for _, tt := range []struct {
		name  string
		width int64
	}{
		{"desktop", 1200},
		{"phone", 360},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := chromedp.NewContext(allocCtx)
			defer cancel()
			ctx, cancelTimeout := context.WithTimeout(ctx, 20*time.Second)
			defer cancelTimeout()
			var got headLayout
			if err := chromedp.Run(ctx,
				chromedp.EmulateViewport(tt.width, 800),
				chromedp.Navigate(srv.URL+"/cases/"+c.ID),
				chromedp.Evaluate(`(() => {
					const head = document.querySelector(".packet .section-head");
					const h2 = head.querySelector("h2").getBoundingClientRect();
					const btn = head.querySelector("button").getBoundingClientRect();
					const box = head.getBoundingClientRect();
					return {
						H2Top: h2.top, H2Bottom: h2.bottom, BtnTop: btn.top, BtnBottom: btn.bottom,
						BtnRight: btn.right, HeadRight: box.right, BtnWidth: btn.width, HeadWidth: box.width,
						FieldBtnWidth: document.querySelector(".packet .copy-field").getBoundingClientRect().width,
						H2Margin: getComputedStyle(head.querySelector("h2")).marginBottom,
						Align: getComputedStyle(head).alignItems,
					};
				})()`, &got),
			); err != nil {
				t.Fatal(err)
			}
			if mid := (got.BtnTop + got.BtnBottom) / 2; mid < got.H2Top || mid > got.H2Bottom {
				t.Errorf("Copy (%.0f–%.0f) is not on the heading row (%.0f–%.0f)", got.BtnTop, got.BtnBottom, got.H2Top, got.H2Bottom)
			}
			if got.Align != "baseline" || got.H2Margin != "0px" {
				t.Errorf("heading row align-items %q, h2 margin-bottom %q; want baseline and 0px", got.Align, got.H2Margin)
			}
			if got.HeadRight-got.BtnRight > 1 {
				t.Errorf("Copy ends %.0fpx before the row's right edge", got.HeadRight-got.BtnRight)
			}
			if got.BtnWidth > got.HeadWidth/2 {
				t.Errorf("Copy is %.0fpx wide in a %.0fpx row", got.BtnWidth, got.HeadWidth)
			}
			if got.FieldBtnWidth > got.HeadWidth/2 {
				t.Errorf("a field's Copy is %.0fpx wide in a %.0fpx row", got.FieldBtnWidth, got.HeadWidth)
			}
		})
	}
}
