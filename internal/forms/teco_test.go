package forms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/access"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/packet"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
	"github.com/Ackberry/moth/internal/web"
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
		packetZip    string
		other        bool
		wantPole     string
		wantLocation string
	}{
		{name: "legacy grid", pole: "2714845261", inbox: inbox, wantPole: "2714845261"},
		{name: "legacy grid with packet ZIP", pole: "2714845261", inbox: inbox, packetZip: zip, wantPole: "2714845261"},
		// Choosing Other reveals TECO's 100-character explanation box. The packet
		// explanation must fit it whole and still lead with the pole ID.
		{name: "other problem with explanation", pole: "2714845261", inbox: inbox, other: true, wantPole: "2714845261"},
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
				InboxEmail:   tt.inbox,
				ReporterName: "Ada Lovelace",
				Lat:          28.054591,
				Lon:          -82.398268,
				Decision:     routing.Decision{Agency: routing.AgencyTECO, PoleID: tt.pole, Location: address, Zip: tt.packetZip},
			})
			download := downloadSavedTECOCase(t, p)
			values, ok := download.TECOValues()
			if !ok {
				t.Fatal("TECO packet was rejected")
			}
			problem, explanation := values.Problem, ""
			if tt.other {
				problem, explanation = tecoOtherIssue, values.Explanation
				values.Problem = problem
				if !strings.HasPrefix(explanation, "Pole ID (TECO legacy grid): "+tt.pole) {
					t.Fatalf("explanation does not lead with the pole ID: %q", explanation)
				}
			}
			var prompts []string
			err := prepareTECO(s, values, func(ctx context.Context, message string) error {
				switch {
				case message == captchaPrompt:
					prompts = append(prompts, "CAPTCHA")
					return chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector("#complete").click()`, nil))
				case strings.Contains(message, "daytime phone number"):
					prompts = append(prompts, "missing details")
					if got := strings.Contains(message, "email and matching confirmation"); got != (tt.inbox == "") {
						t.Fatalf("unexpected email prompt in %q", message)
					}
					// A valid packet ZIP is already in the form; otherwise the reporter types it.
					if got := strings.Contains(message, "ZIP"); got != (tt.packetZip == "") {
						t.Fatalf("ZIP prompt = %t with packet ZIP %q: %q", got, tt.packetZip, message)
					}
					actions := []chromedp.Action{
						chromedp.SetValue(`[name="CustPhoneArea"]`, "813", chromedp.ByQuery),
						chromedp.SetValue(`[name="CustPhonePre"]`, "555", chromedp.ByQuery),
						chromedp.SetValue(`[name="CustPhoneSub"]`, "0100", chromedp.ByQuery),
						chromedp.SetValue(`[name="__field_13748"]`, inbox, chromedp.ByQuery),
						chromedp.SetValue(`[name="__field_13725"]`, inbox, chromedp.ByQuery),
					}
					if tt.packetZip == "" {
						actions = append(actions, chromedp.SetValue(`[name="Zip"]`, zip, chromedp.ByQuery))
					}
					return chromedp.Run(ctx, actions...)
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
				"__field_13746": "Ada",
				"__field_13747": "Lovelace",
				"__field_13748": inbox,
				"__field_13725": inbox,
				"__field_13749": values.LightType,
				"__field_13750": "No",
				"__field_13751": "",
				"__field_13753": problem,
				"__field_13754": explanation,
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
			var correctedCity string
			if err := chromedp.Run(s.ctx,
				chromedp.SetValue(`[name="City"]:read-write`, "Temple Terrace", chromedp.ByQuery),
				chromedp.Value(`[name="City"]`, &correctedCity, chromedp.ByQuery),
			); err != nil {
				t.Fatal(err)
			}
			if correctedCity != "Temple Terrace" {
				t.Errorf("reporter's review edit did not stick: %q", correctedCity)
			}
			if got := submissions.Load(); got != 0 {
				t.Fatalf("assistance submitted %d report(s)", got)
			}
		})
	}
}

// downloadSavedTECOCase exercises the private case page and the packet export
// before passing the same JSON data the local helper reads to the form adapter.
func downloadSavedTECOCase(t *testing.T, p packet.Packet) packet.Packet {
	t.Helper()
	const casePath = "/cases/teco-fixture"
	const packetPath = casePath + "/teco-packet"

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: "teco-fixture", Agency: routing.AgencyTECO, Status: cases.StatusReady, Packet: p}); err != nil {
		t.Fatal(err)
	}
	h, err := (&web.Server{Engine: &engine.Engine{Store: st}}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	invite, err := (access.Owner{Dir: st.Dir()}).Invite(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"invite": {invite}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://"+req.Host)
	login := httptest.NewRecorder()
	h.ServeHTTP(login, req)
	cookies := login.Result().Cookies()
	if login.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("case owner sign-in returned %d", login.Code)
	}

	pageReq := httptest.NewRequest(http.MethodGet, casePath, nil)
	pageReq.AddCookie(cookies[0])
	page := httptest.NewRecorder()
	h.ServeHTTP(page, pageReq)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `href="`+packetPath+`"`) {
		t.Fatalf("case page returned %d or lacked the filing packet link", page.Code)
	}

	req = httptest.NewRequest(http.MethodGet, packetPath, nil)
	req.AddCookie(cookies[0])
	download := httptest.NewRecorder()
	h.ServeHTTP(download, req)
	if download.Code != http.StatusOK {
		t.Fatalf("filing packet download returned %d", download.Code)
	}
	var report packet.Packet
	if err := json.Unmarshal(download.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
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
