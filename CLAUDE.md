# Agent rules for this repo

- **Never run Docker on this PC.** No `docker build`, `docker run`, `docker compose`, buildx, or starting Docker Desktop or WSL for containers, not even as a test or gate. Container images are built only by GitHub Actions (GHCR), and Dokploy on the VPS runs them. Check a Dockerfile by reading it, and check the Go binary with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build`.
- Never stop, restart or reconfigure the installed ParentalControl service, and never touch `C:\ProgramData\ParentalControl`. For a scratch host, set `PARENTAL_CONTROL_WEB_PORT` and `PARENTAL_CONTROL_DATA_DIR` to a temp folder.
- No `Co-Authored-By` or other attribution lines in commits or PRs. Do not push unless the coordinator says so.
- Before handing over any change to the VPS pages (chat, family app, phone link, sign-in), run the real-browser check: `node tests/browser/family-app.e2e.mjs` (needs Go and Edge or Chrome; it starts its own pcserver on a free port with a temp data folder). Unit tests alone missed a dead socket, a server-wide deadlock and stacked sheets in project 5.
