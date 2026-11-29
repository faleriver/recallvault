# RecallVault Clipper (Manifest V3 Browser Extension)

Minimal-permission Manifest V3 extension (`activeTab`, `scripting`, `storage`, `optional_host_permissions`) for Chrome, Edge, and Firefox that captures already-rendered authenticated DOM snapshots behind login walls straight to your self-hosted Go gateway (`POST /direct/v1/ingest/webpage`).

## Load Unpacked (Chrome / Edge)
1. Open `chrome://extensions` and enable **Developer mode**.
2. Click **Load unpacked** and select `apps/extension/`.
3. Open the RecallVault popup, enter your self-hosted server URL (e.g. `http://localhost:8080`) and an `rv_pat_` Personal Access Token minted in `/settings`, click **Save Config**, and click **Test Connection**.
4. Press **`Alt+S`** on any webpage to capture its sanitized rendered DOM snapshot (with 2-second Shadow DOM confirmation toast).

## Verification
```bash
make test-ext
```
