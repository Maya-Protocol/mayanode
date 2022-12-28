FROM golang:1.18.0


# hadolint ignore=DL3008,DL4006
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
    && apt-get install -y jq \
    curl git jq make protobuf-compiler xz-utils sudo \
    && rm -rf /var/cache/apt/lists \
    && go install mvdan.cc/gofumpt@latest 
