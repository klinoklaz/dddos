CF ?= dev.yaml

.PHONY: run recall release

run:
# avoid trapping signals in the `go run` tool
	@go build .
	@./dddos -f $(CF)

recall:
	git tag --delete $(V)
	git push --delete origin $(V)

release:
ifeq ($(shell git branch --show-current), main)
	git tag $(V) HEAD
	git push --tags origin main
endif