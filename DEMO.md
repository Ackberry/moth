# Moth demo walkthrough

Moth helps one Tampa reporter follow a dark streetlight from the first photo to a follow-up that checks whether the lamp is on. This walkthrough uses a seeded case and simulated agency updates.

| Step | What happens |
| --- | --- |
| Capture the outage | The owner signs in and records a photo, the location, and a pole tag if it is legible. The sample is at Fowler Avenue and 51st Street. |
| Route the report | Moth identifies Tampa Electric and shows pole `2714845261`. It prepares a copy-paste packet with the information needed for the agency form. |
| File and track | The owner reviews the form and submits it. In this walkthrough, the sample is already marked **Submitted** under the fictional request number `TECO-10001`. |
| Record closure | The simulated closure email moves the case to **Awaiting re-photo**. Moth records the update and saves a follow-up draft for review. |
| Verify the lamp | A follow-up photo of the same pole gives the case a **Fixed** or **Not fixed** verdict. The still-dark path saves a draft reopen note. |
| Invite a reviewer | The owner previews a read-only case link. A reviewer opens it in a signed-out browser and sees the timeline and both photos. The owner can revoke the link from the case. |

## Reproduce locally

Run from the repository root using a throwaway data directory. The example uses mock vision and drafting with a seeded report, so the walkthrough requires no real report, inbox, or outbound mail.

```bash
export DATA_DIR="$(mktemp -d)"
export MOTH_MOCK=true MOTH_DEMO=true
go run ./cmd/moth seed
go run ./cmd/moth owner invite
go run ./cmd/moth
```

1. Open `http://127.0.0.1:8080`, enter the invitation code, and open **demo-fowler**.
2. Review the TECO packet and the sample filing on the timeline. Choose **Simulate a closed email**.
3. Upload a sample JPEG as the follow-up photo and choose the mock **Fixed** verdict. Repeat from fresh seed data to try **Not fixed**.
4. Choose **Share**, preview the shared view, and create a link with the two optional disclosures unchecked. Open the link in a signed-out window. Then revoke it from the owner session and reload the reviewer page to see access end.

The public interactive demo is deferred until after the pilot. [Follow-up issue #13](https://github.com/Ackberry/moth/issues/13)
