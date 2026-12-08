package main

import (
	"html/template"
	"net/http"
)

type productCard struct{ Title, Body string }
type productPage struct {
	Title, Heading, Intro string
	Home                  bool
	Cards                 []productCard
}

var productPages = map[string]productPage{
	"/{$}": {Title: "Product", Heading: "Get every solar complaint ready to reply.", Intro: "Track the notice deadline, collect the right evidence, and give your team one case record from first visit to filing.", Home: true,
		Cards: []productCard{
			{"See what’s due", "Track the date on each notice and spot overdue or upcoming replies in your complaint queue."},
			{"Collect the right proof", "Assign evidence requests to technicians and send corrected photos back for review."},
			{"Keep a filing record", "Export an approved PDF and record the external submission reference. Earlier versions stay available."},
		}},
	"/features": {Title: "Features", Heading: "Everything in the service desk.", Intro: "See what each person can do from complaint intake to the final filing record.",
		Cards: []productCard{
			{"Complaint queue", "Search by case or installation and filter by status. See active, due-soon and overdue cases."},
			{"Notice deadlines", "Use the deadline on each notice. Record changes without losing the earlier filing record."},
			{"Service history", "Link service visit notes to each complaint and retain a dated activity timeline."},
			{"Evidence checklist", "Request visit photos, attach proof to the right item, and withdraw requests with a reason."},
			{"Review and correction", "Accept or reject evidence, return cases for changes, and approve a reviewed revision."},
			{"Response PDF", "A background worker generates the packet with accepted photos and their evidence checksums."},
			{"Submission log", "File through the required external channel and record the receipt in SuryaProof."},
			{"Drafting help", "Prepare a facts-based draft offline. A configured local model can draft on synthetic demo cases."},
			{"Private team workspace", "Create an independent workspace or join one with an invitation as a technician or reviewer."},
		}},
	"/how-it-works": {Title: "How it works", Heading: "From first notice to filed reply.", Intro: "Follow a complaint about an inverter that keeps shutting down.",
		Cards: []productCard{
			{"1. Coordinator logs the case", "Select an installation reference and enter the due date from the notice."},
			{"2. Technician adds evidence", "Record what happened on the visit and attach the requested inverter photo."},
			{"3. Reviewer checks the work", "Reject a mismatched photo with a reason. Accept corrected proof and approve the case."},
			{"4. Worker prepares the packet", "Export the approved version. It remains available when a revised notice reopens the case."},
			{"5. Coordinator records filing", "Download the reviewed PDF, submit through the official channel, and enter the receipt reference."},
		}},
	"/how-its-built": {Title: "How it’s built", Heading: "Inside SuryaProof.", Intro: "Read the architecture and explore the actual implementation in the GitHub repository.",
		Cards: []productCard{
			{"Go web service", "Serves the application and checks permissions before reading or changing workspace records."},
			{"TypeScript interface", "Compiles to browser JavaScript and ships with the Go application."},
			{"PostgreSQL", "Stores cases, accounts, sessions, evidence and export jobs. Each workspace has a separate scope."},
			{"Background PDF worker", "Claims queued approvals, checks evidence hashes and saves the packet against the approved revision."},
			{"Session and role boundaries", "Passwords are hashed. Coordinators invite teammates using one-time codes with a 24-hour expiry."},
			{"Local deployment", "Docker Compose starts PostgreSQL, the web service and the worker. The repository includes setup and integration tests."},
		}},
}

var productTemplate = template.Must(template.ParseFS(assets, "web/product.html"))

func serveProduct(page productPage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = productTemplate.Execute(w, page)
	}
}
