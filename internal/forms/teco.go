package forms

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Ackberry/moth/internal/packet"
)

const (
	tecoForm       = `form[id="f6840966-1f97-4952-972f-bd81c3cf05fd"]`
	tecoStep       = tecoForm + ` section[data-f-type="step"][data-f-stepindex="0"]`
	tecoSend       = `button[type="submit"][data-f-element-name="__field_13700"]`
	tecoOtherIssue = "Other please explain"
	captchaPrompt  = "Complete the CAPTCHA in the open browser tab."
)

// AssistTECO prepares the official TECO form and prompts the reporter to take
// action in the browser. If the form was opened, the returned session is handed
// off even when assistance fails. The caller can wait on HandOff and then Close.
func AssistTECO(ctx context.Context, report packet.Packet, prompt func(context.Context, string) error) (*Session, error) {
	values, ok := report.TECOValues()
	if !ok {
		return nil, errors.New("assisted filing requires a TECO packet")
	}
	if prompt == nil {
		return nil, errors.New("assisted filing requires a reporter prompt")
	}
	session, err := Open(ctx, packet.TECOFormURL)
	if err != nil {
		return nil, err
	}
	return session, prepareTECO(session, values, prompt)
}

// tecoAdapter tracks whether the reporter already acknowledged the visible
// challenge. Some challenge widgets stay on the page after completion.
type tecoAdapter struct {
	session            *Session
	prompt             func(context.Context, string) error
	challengeConfirmed bool
}

func prepareTECO(session *Session, values packet.TECOFormValues, prompt func(context.Context, string) error) error {
	defer session.HandOff()
	a := tecoAdapter{session: session, prompt: prompt}

	poleAnswer, locationField, location := "No", "__field_13758", values.LocationWithoutPole
	if values.PoleID != "" {
		poleAnswer, locationField, location = "Yes", "__field_13771", values.PoleID
	}

	for _, choice := range []struct{ field, value string }{
		{"__field_13749", values.LightType},
		{"__field_13750", values.PaysForLight},
		{"__field_13753", values.Problem},
		{"__field_13756", poleAnswer},
		{"__field_13759", values.Access},
	} {
		if err := a.choose(choice.field, choice.value); err != nil {
			return err
		}
	}
	// The explanation is shown only for Other. The normal outage choice leaves it hidden.
	if values.Problem == tecoOtherIssue {
		if err := a.fill("__field_13754", values.Explanation); err != nil {
			return err
		}
	}
	for _, field := range []struct{ name, value string }{
		{"__field_13746", values.FirstName},
		{"__field_13747", values.LastName},
		{"__field_13748", values.Email},
		{"__field_13725", values.VerifyEmail},
		{locationField, location},
		{"__field_13766", values.Address},
		{"City", values.City},
	} {
		if err := a.fill(field.name, field.value); err != nil {
			return err
		}
	}
	// TECO's ZIP box is a number input, which fill's text-only selector skips. A blank ZIP
	// leaves the box for the reporter, as missingDetails asks once a city is filled.
	if strings.TrimSpace(values.Zip) != "" {
		if err := a.ready(); err != nil {
			return err
		}
		if err := a.session.Fill(tecoStep+` input:not([type="hidden"])[name="Zip"]`, values.Zip); err != nil {
			return err
		}
	}

	// The published form has one step. Its Send button is the final action.
	for {
		if err := a.ready(); err != nil {
			return err
		}
		missing, err := a.missingDetails(locationField, values.State, values.Problem)
		if err != nil || len(missing) == 0 {
			return err
		}
		message := "In the open TECO form, enter or correct " + strings.Join(missing, ", ") + "."
		if err := a.pause(message); err != nil {
			return err
		}
	}
}

// ready checks for a reporter handoff before touching the form and recognizes
// the known single-page layout. A changed form stays open for manual filing.
func (a *tecoAdapter) ready() error {
	var state struct {
		Challenge bool
		Form      bool
	}
	for {
		if err := a.session.evaluate(`([form, step, send]) => {
			const challenge = 'iframe[src*="/recaptcha/"], iframe[src*="hcaptcha.com/"], ' +
				'iframe[src*="challenges.cloudflare.com/"], .g-recaptcha, .h-captcha, .cf-turnstile, [data-f-type="captcha"]';
			return {
				Challenge: Array.from(document.querySelectorAll(challenge)).some(
					el => el.checkVisibility({visibilityProperty: true})),
				Form: document.querySelectorAll(form).length === 1 &&
					document.querySelectorAll(form + ' section[data-f-type="step"]').length === 1 &&
					document.querySelectorAll(step + ' ' + send).length === 1,
			};
		}`, &state, tecoForm, tecoStep, tecoSend); err != nil {
			return fmt.Errorf("check the TECO form: %w", err)
		}
		if !state.Challenge {
			a.challengeConfirmed = false
		}
		if !state.Challenge || a.challengeConfirmed {
			break
		}
		if err := a.pause(captchaPrompt); err != nil {
			return err
		}
		a.challengeConfirmed = true
	}
	if !state.Form {
		return errors.New("the TECO form layout changed. Continue in the browser with the copy-paste packet")
	}
	return nil
}

func (a *tecoAdapter) pause(message string) error {
	return a.session.Pause(func(ctx context.Context) error {
		return a.prompt(ctx, message)
	})
}

func (a *tecoAdapter) fill(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if err := a.ready(); err != nil {
		return err
	}
	return a.session.Fill(tecoStep+` input[type="text"][name="`+name+`"]`, value)
}

// choose uses the option's submitted value so a reordered or relabeled choice
// cannot select a different answer. It preserves an existing conflicting selection.
func (a *tecoAdapter) choose(name, value string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.session.apply("choose from", `([selector, value]) => {
		const options = Array.from(document.querySelectorAll(selector));
		const matches = options.filter(option => option.value === value);
		if (matches.length !== 1) return false;
		const option = matches[0];
		if (!option.checkVisibility({visibilityProperty: true}) || option.matches(":disabled")) return false;
		if (option.checked) return true;
		if (options.some(other => other.checked)) return false;
		option.click();
		return option.checked;
	}`, tecoStep+` input[name="`+name+`"]:is([type="radio"], [type="checkbox"])`, value)
}

// missingDetails checks TECO's split phone fields and paired email addresses.
// The city/state/ZIP group can be left blank, but a supplied city needs a ZIP.
func (a *tecoAdapter) missingDetails(locationField, state, problem string) ([]string, error) {
	var missing []string
	err := a.session.evaluate(`([step, locationField, state, problem, otherIssue]) => {
		const fields = document.querySelector(step);
		const value = name => {
			const matches = fields.querySelectorAll('input:not([type="hidden"])[name="' + name + '"]');
			if (matches.length !== 1 || !matches[0].checkVisibility({visibilityProperty: true}) ||
				matches[0].matches(":disabled")) throw new Error("unexpected TECO field " + name);
			return matches[0].value.trim();
		};
		const missing = [];
		if (!value("__field_13746")) missing.push("first name");
		if (!value("__field_13747")) missing.push("last name");
		const email = value("__field_13748");
		if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) || email !== value("__field_13725")) {
			missing.push("email and matching confirmation");
		}
		if (!/^\d{3}$/.test(value("CustPhoneArea")) || !/^\d{3}$/.test(value("CustPhonePre")) ||
			!/^\d{4}$/.test(value("CustPhoneSub"))) missing.push("daytime phone number");
		if (locationField === "__field_13771") {
			if (!/^(\d{6}|\d{10})$/.test(value(locationField))) missing.push("pole number");
		} else if (!value(locationField)) {
			missing.push("intersection or landmark");
		}
		if (problem === otherIssue && !value("__field_13754")) missing.push("problem explanation");
		if (value("State") !== (state || "FL")) throw new Error("unexpected TECO state field");
		const city = value("City");
		const zip = value("Zip");
		if ((city || zip) && (!city || !/^\d{5}$/.test(zip))) missing.push("city and 5-digit ZIP code");
		return missing;
	}`, &missing, tecoStep, locationField, state, problem, tecoOtherIssue)
	if err != nil {
		return nil, fmt.Errorf("check required TECO details: %w", err)
	}
	return missing, nil
}
