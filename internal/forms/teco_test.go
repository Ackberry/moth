package forms

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/packet"
	"github.com/Ackberry/moth/internal/routing"
)

func TestAssistTECORejectsUnsupportedAgency(t *testing.T) {
	report := packet.Build(packet.Input{Decision: routing.Decision{Agency: routing.AgencyTampa}})
	s, err := AssistTECO(context.Background(), report, func(context.Context, string) error {
		t.Fatal("unsupported packet reached a reporter prompt")
		return nil
	})
	if s != nil || err == nil {
		t.Fatalf("AssistTECO() = (%v, %v), want no browser for a Tampa packet", s, err)
	}
}

func TestTECOBrowserAdapter(t *testing.T) {
	const address = "Fowler Ave and 51st"
	const inbox = "moth@example.com"
	const zip = "33617"
	for _, tt := range []struct {
		name         string
		pole         string
		challenge    bool
		inbox        string
		wantPole     string
		wantLocation string
	}{
		{name: "legacy grid", pole: "2714845261", inbox: inbox, wantPole: "2714845261"},
		{name: "location and challenge", pole: "FW56", challenge: true, wantLocation: address + " (28.054591, -82.398268)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var submissions atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					submissions.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				http.ServeFile(w, r, "testdata/teco.html")
			}))
			t.Cleanup(server.Close)
			formURL := server.URL
			if tt.challenge {
				formURL += "?challenge"
			}
			s, _ := openFixtureSession(t, formURL)
			p := packet.Build(packet.Input{
				InboxEmail: tt.inbox,
				Lat:        28.054591,
				Lon:        -82.398268,
				Decision:   routing.Decision{Agency: routing.AgencyTECO, PoleID: tt.pole, Location: address},
			})
			values, ok := p.TECOValues()
			if !ok {
				t.Fatal("TECO packet was rejected")
			}
			var prompts []string
			err := prepareTECO(s, values, func(ctx context.Context, message string) error {
				switch {
				case message == captchaPrompt:
					prompts = append(prompts, "CAPTCHA")
					return chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector("#complete").click()`, nil))
				case strings.Contains(message, "daytime phone number") && strings.Contains(message, "ZIP"):
					prompts = append(prompts, "missing details")
					if got := strings.Contains(message, "email and matching confirmation"); got != (tt.inbox == "") {
						t.Fatalf("unexpected email prompt in %q", message)
					}
					return chromedp.Run(ctx,
						chromedp.SetValue(`[name="CustPhoneArea"]`, "813", chromedp.ByQuery),
						chromedp.SetValue(`[name="CustPhonePre"]`, "555", chromedp.ByQuery),
						chromedp.SetValue(`[name="CustPhoneSub"]`, "0100", chromedp.ByQuery),
						chromedp.SetValue(`[name="Zip"]`, zip, chromedp.ByQuery),
						chromedp.SetValue(`[name="__field_13748"]`, inbox, chromedp.ByQuery),
						chromedp.SetValue(`[name="__field_13725"]`, inbox, chromedp.ByQuery),
					)
				default:
					return errors.New("unexpected reporter prompt")
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			wantPrompts := []string{"missing details"}
			poleAnswer := "Yes"
			if tt.challenge {
				wantPrompts = []string{"CAPTCHA", "missing details"}
				poleAnswer = "No"
			}
			if !reflect.DeepEqual(prompts, wantPrompts) {
				t.Fatalf("prompts = %v, want %v", prompts, wantPrompts)
			}

			var fields map[string]string
			var compositeAddress string
			if err := chromedp.Run(s.ctx,
				chromedp.Evaluate(`Object.fromEntries(new FormData(document.querySelector("form")))`, &fields),
				chromedp.Value("#address", &compositeAddress, chromedp.ByQuery),
			); err != nil {
				t.Fatal(err)
			}
			if compositeAddress != address {
				t.Errorf("address input handler produced %q, want %q", compositeAddress, address)
			}
			for name, want := range map[string]string{
				"__field_13746": "Moth",
				"__field_13747": "Agent",
				"__field_13748": inbox,
				"__field_13725": inbox,
				"__field_13749": values.LightType,
				"__field_13750": "No",
				"__field_13751": "",
				"__field_13753": "Light stays off",
				"__field_13754": "",
				"__field_13756": poleAnswer,
				"__field_13771": tt.wantPole,
				"__field_13758": tt.wantLocation,
				"__field_13766": address,
				"__field_13759": values.Access,
				"City":          "Tampa",
				"State":         "FL",
				"Zip":           zip,
			} {
				if got, ok := fields[name]; !ok || got != want {
					t.Errorf("form field %q = %q (present: %t), want %q", name, got, ok, want)
				}
			}
			if err := s.Fill(`[name="City"]`, "another city"); !errors.Is(err, errHandoff) {
				t.Errorf("fill after review returned %v", err)
			}
			if got := submissions.Load(); got != 0 {
				t.Fatalf("assistance submitted %d report(s)", got)
			}
		})
	}
}

func TestTECOLeavesChangedFormForManualFiling(t *testing.T) {
	fixture, err := os.ReadFile("testdata/teco.html")
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(fixture), `data-f-element-name="__field_13700"`, `data-f-element-name="other-send"`, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(changed))
	}))
	t.Cleanup(server.Close)
	s, _ := openFixtureSession(t, server.URL)
	report := packet.Build(packet.Input{Decision: routing.Decision{Agency: routing.AgencyTECO}})
	values, _ := report.TECOValues()
	err = prepareTECO(s, values, func(context.Context, string) error {
		t.Fatal("changed form reached a reporter prompt")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "copy-paste packet") {
		t.Fatalf("changed layout returned %v, want copy-paste fallback", err)
	}
	var firstName string
	if err := chromedp.Run(s.ctx, chromedp.Value(`[name="__field_13746"]`, &firstName, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	if firstName != "" || !s.handedOff {
		t.Errorf("changed layout was touched or not handed off (first name %q, handed off %t)", firstName, s.handedOff)
	}
}
