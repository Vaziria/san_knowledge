# The runner image of `san test e2e` on the e2e PC (tools/san/docs/readme.md):
# Node and the system libraries Chromium needs (Playwright's image), plus Go
# and git. The browsers themselves are not taken from the image: each suite
# installs the Chromium of its own Playwright version into /cache, which the
# run mounts and keeps between runs.
FROM mcr.microsoft.com/playwright:v1.61.1-noble

ARG GO_VERSION=1.26.0

RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates curl \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" | tar -C /usr/local -xz

# GOTOOLCHAIN=auto: a module that asks for a newer Go gets it (kept in the
# module cache under /cache).
ENV PATH=/usr/local/go/bin:$PATH \
    GOTOOLCHAIN=auto \
    GOFLAGS=-buildvcs=false

WORKDIR /work
