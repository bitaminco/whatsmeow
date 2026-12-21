# Local whatsmeow patches

Copy of `go.mau.fi/whatsmeow v0.0.0-20261214203855-46e3a362c919`, used via `replace` in `go.mod`.

## broadcast.go: status recipients as phone numbers only

WhatsApp rejects a status sent to a mix of `@lid` and phone-number recipients with `server returned error 400` (upstream issue tulir/whatsmeow#1293). The status privacy list can come back as LIDs, and whatsmeow always adds the sender's own phone number, so:

- "Only share with…" (whitelist): a LID list plus our phone number was mixed, and failed (seen on iPhone-primary accounts).
- "My contacts" / "My contacts except…": contacts stored under a LID mixed with phone-number contacts, and LID exclusions never matched phone-keyed contacts.

`getStatusBroadcastRecipients` now sends every recipient as a phone number (`statusRecipientsToPN`):

- LIDs are mapped with `Store.LIDs.GetPNForLID`; a LID with no mapping is dropped (logged as a warning), so the list never mixes.
- Exclusions are mapped to phone numbers first, so they still match contacts stored under a LID.
- The same person listed as both LID and phone number is sent once.

Upstream alternative: tulir/whatsmeow#1294 (open, unreviewed) sends everything as LIDs instead.

To drop this copy: once upstream fixes #1293, bump whatsmeow, then remove `third_party/whatsmeow`, the `replace` line in `go.mod` and `COPY third_party` in `Containerfile`.
