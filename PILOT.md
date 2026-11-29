# Real streetlight report pilot

Use one genuine outage to verify filing, receipt of an agency reply, closure, and the follow-up photo. [Issue #9](https://github.com/Ackberry/moth/issues/9) tracks the results.

## Before filing

- [ ] Sign in as the owner on the [live Moth deployment](README.md#configure-live-providers). Confirm it uses a `DATA_DIR` separate from seeded demo cases and runs with `MOTH_MOCK=false` and `MOTH_DEMO=false`.
- [ ] Upload a photo of the outage and record its location and any legible pole tag. From a signed-out session, verify that both the case and original photo URLs return `404`. Check the routing explanation and packet against the pole and location before opening the agency form.
- [ ] Confirm the [AgentMail integration](README.md#agentmail-setup-and-verification) can receive a signed callback or poll the configured inbox. Privately verify that the contact email in the report packet is the address of that inbox.

## File and check the first reply

- [ ] Use [assisted filing for TECO](README.md#assisted-teco-filing) or the case's copy-paste packet. If assisted filing stalls, finish with the packet. Use the configured inbox as the contact email if the form accepts it. The reporter completes any CAPTCHA, reviews the details, and presses the agency's final submit button.
- [ ] Return to the owner case and use **I submitted this**. Save the agency request number if the form displays one. If the agency gives no number, record submission with the field blank. If a reply has already advanced the case and the form is unavailable, record the gap and keep the agency reference in private notes.
- [ ] When the first genuine reply arrives, verify it in the configured inbox and check the timeline of the intended case. Record whether it appeared once, how it was classified, the resulting status, and whether any unrelated case changed. For a confirmation, check that Moth captured the agency reference if the message supplied one.
- [ ] If the reply reaches the inbox but the case stays unchanged, check privately whether the email includes a known agency request number, the Moth case ID, or the pole ID. A reply with only a previously unknown reference can be unmatched. Record the gap and investigate using the original filing.

## Check closure and re-photo

- [ ] When the agency reports closure, verify that the intended case moves to **Awaiting re-photo** and contains an unsent re-photo draft.
- [ ] Upload a fresh photo of the same pole. Record whether Moth's **Fixed** or **Not fixed** verdict agrees with what the reporter saw. If Moth reports **Not fixed**, verify that it saves an unsent reopen draft.

## Record the walkthrough

Add the observed milestones to the walkthrough as they happen. Record the agency, route evidence at a general level, filing method, whether a reference was available, case status and event counts at each milestone, and any gaps. Mark stages that depend on a future agency response or field visit as pending.

Keep reporter and contact details, exact locations, pole and case identifiers, agency references, private links, photos, and inbox contents in private records. In GitHub, describe any failure in your own words and use synthetic values if an example is needed.
