FUZZTIME ?= 1m
GOVULNCHECK = golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: help install try check vuln fuzz explore dist

help: ## list these commands
	@awk -F ':.*## ' '/^[a-z]+:.*## / { printf "make %-9s %s\n", $$1, $$2 }' Makefile

install: ## install i5 from this code
	go install ./cmd/i5

try: ## a shell where i5 is this code, on throwaway data
	@dir=$$(mktemp -d) && go build -o $$dir/i5 ./cmd/i5 && \
		ISSUES_DIR=$$dir PATH=$$dir:$$PATH $${SHELL:-sh}

check: vuln ## what CI checks: format, vet, tests, vulnerabilities, macOS
	@files=$$(gofmt -l .) && test -z "$$files" || { echo "run gofmt -w on: $$files"; exit 1; }
	go vet ./...
	go test ./...
	GOOS=darwin go vet ./...

vuln: ## known vulnerabilities in the code that i5 calls; needs the network
	go run $(GOVULNCHECK) ./...

# The daemon runs in the background, so coverage varies between equal runs, and
# Go would spend its time trying to make inputs smaller.
fuzz: ## random sessions of agents and a person (FUZZTIME=1m)
	go test ./cmd/i5 -run '^$$' -fuzz FuzzSessions -fuzztime $(FUZZTIME) -fuzzminimizetime 10x

explore: ## random keys in the interface, by Bombadil (FUZZTIME=1m); needs npx
	explore/explore.sh $(FUZZTIME)

dist: ## the archives of a release, from the current commit
	./dist.sh
