# SuryaProof Go edition

A Go and TypeScript rebuild of the SuryaProof complaint-response workflow. PostgreSQL is required. The web process authorises requests and queues immutable case snapshots. A separate Go worker generates PDFs with verified evidence digests. Repeated export requests for one approved version return the same job, and completing an old job cannot overwrite a revised case.

## Windows demo with Docker Desktop

Install Git, VS Code and Docker Desktop with the WSL 2 backend. Start Docker Desktop. Open **Terminal → New Terminal** in VS Code and select PowerShell. For a fresh checkout:

```powershell
git clone https://github.com/Hariharans1971/SuryaProof1.git
cd SuryaProof1
code .
```

In the repository's PowerShell terminal, generate URL-safe local credentials. This writes only to your ignored `.env` file and aborts if it already exists.

```powershell
if (Test-Path .env) { throw '.env already exists. Keep the existing values.' }
$dbSecret = [guid]::NewGuid().ToString('N') + [guid]::NewGuid().ToString('N')
$demoSecret = [guid]::NewGuid().ToString('N')
@("POSTGRES_PASSWORD=$dbSecret", "SURYA_DEMO_PASSWORD=$demoSecret") | Set-Content -Encoding ascii .env
Remove-Variable dbSecret,demoSecret
git check-ignore .env
```

Then start the database, web service and worker:

```powershell
docker compose up --build -d
```

Open [SuryaProof](http://localhost:8000). Browse **Features**, **How it works**, and **How it’s built** from the public menu. Choose **Create account** to open a fresh workspace as coordinator, or choose **Sign in** for an existing account. An account uses a lowercase username and a password of at least 12 characters. It does not require an email address.
 
As coordinator, use **Invite teammate** to generate a one-time code for either the technician or reviewer role. It expires after 24 hours. The teammate chooses **Create account → Join with a team invite** and creates their own credentials. New workspaces start with an empty complaint queue.

### Optional shared demo

Load the sample case if you want to try all three roles without provisioning a team:

```powershell
docker compose run --rm -e SURYA_ENABLE_DEMO=1 web seed
```

Sign in as `coordinator`, `technician`, or `reviewer` using your local `SURYA_DEMO_PASSWORD` value. If a previously seeded demo account still shows **Check your credentials**, explicitly sync the demo accounts to the current value:

```powershell
docker compose run --rm -e SURYA_ENABLE_DEMO=1 -e SURYA_RESET_DEMO_PASSWORD=1 web seed
```

The reset applies only to the three synthetic accounts. Existing personal accounts and case data are unaffected.

1. Open the inverter case as coordinator and confirm its fictional notice details.
2. As technician, attach `examples/demo-inverter.png` to the evidence request.
3. As coordinator, send the case for review. As reviewer, accept evidence and approve the case. Rejection reopens the case for a corrected upload.
4. As coordinator, click **Export PDF**, then **Check packet**. Download the finished packet and record a fictional submission receipt.
5. Revise the notice and check that the previous packet and receipt still appear in history.

Useful commands:

```powershell
docker compose ps
docker compose logs --tail=50 web worker
docker compose up --build -d
docker compose down
```

`down` stops the local demo and preserves the database volume. Keep the original database password for that volume. Do not share your `.env`, logs containing credentials, or screenshots of secrets.

Git tracks `.gitignore` so clones get the same exclusions. VS Code Explorer hides it and local secret files. The `.env` file is plaintext and stays local. Use your deployment platform's secret manager for production. No API key is required for the standard draft or the optional local model.

## Native development

Install Go 1.24.6 or later and run PostgreSQL. The web assets are embedded at compile time, so Node is required only to change the TypeScript source.

```powershell
npm install
npm run build
go build -buildvcs=false -o suryaproof.exe .
$env:DATABASE_URL='postgres://USER:PASSWORD@127.0.0.1:5432/suryaproof?sslmode=disable'
$env:SURYA_ENABLE_DEMO='1'
$env:SURYA_DEMO_PASSWORD=[guid]::NewGuid().ToString('N')
.\suryaproof.exe seed
.\suryaproof.exe
```

In a second terminal set the same database URL and run `.\suryaproof.exe worker`. For an existing local Ollama installation with a local model, set `SURYA_OLLAMA_MODEL` before launching the web process. The optional local AI draft accepts synthetic case notes only; standard drafting works without a model or account. Docker Compose does not configure a model server. OpenRouter is omitted because its terms require users to be 18 or older.

## Verification

Set `SURYAPROOF_TEST_DATABASE` to a dedicated PostgreSQL test connection with permission to create schemas, then run `go test -buildvcs=false -v ./...`. The test creates an isolated temporary schema. It drives the HTTP handlers through separate role sessions, races two workers, checks tenant isolation, downloads the generated PDF, and confirms that late exports and revised deadlines preserve history.

## Architecture choices and limits

- **Go net/http + pgx** for a compiled HTTP service and explicit PostgreSQL transactions. Rust/Axum and SQLx are a viable alternative if the team is Rust-first; changing language alone would not improve complaint handling.
- **TypeScript DOM UI** compiled with tsc and embedded in the Go application. No framework runtime or CDN is required. Consider React or Svelte if the interface grows significantly.
- **PostgreSQL row locks and a durable worker queue**. Case rows retain structured JSON for atomic version transitions; tenancy is a relational column. Queue claims use `FOR UPDATE SKIP LOCKED`. Evidence bytes and frozen packets are stored privately in PostgreSQL for this release. Measure backup size and review retention before deciding on an S3-compatible object store.
- **gopdf and Go fonts** for PDF generation, including evidence photos and SHA-256 checksums. A checksum detects changes to stored content; it cannot establish that a site visit happened. Tamil font shaping has not been verified.
- Production requires hardened identity and rate limiting, configurable retention and backups, versioned migrations beyond the bootstrap schema, tenant and staff administration, and hosted roll-out checks. There is no automatic filing to MNRE. The packaged Docker definition is for local demonstration.

## Research and product decisions

SuryaHub already describes a complaint evidence-pack workflow. This build focuses on version control: revised notice, corrected evidence, durable export, and preserved submission history. Treat time saved and competitor differentiation as hypotheses until tested with equivalent cases.

- [SuryaHub complaint-log and evidence workflow](https://suryahub.com/blog/solar-vendor-complaint-log/)
- [Go standard HTTP routing documentation](https://go.dev/doc/go1.22)
- [pgx PostgreSQL toolkit](https://github.com/jackc/pgx)
- [Rust Axum](https://github.com/tokio-rs/axum) and [SQLx](https://github.com/launchbadge/sqlx)
- [TypeScript handbook](https://www.typescriptlang.org/docs/)
- [PostgreSQL SELECT and row locking](https://www.postgresql.org/docs/current/sql-select.html)
- [GoPdf](https://github.com/signintech/gopdf)
- [Ollama local API](https://docs.ollama.com/api/introduction)
- [OpenRouter eligibility](https://openrouter.ai/terms/)
