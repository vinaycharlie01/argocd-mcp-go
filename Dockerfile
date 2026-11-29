# syntax=docker/dockerfile:1
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG GIT_COMMIT=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/vinaycharlie01/argocd-mcp-go/pkg/version.Version=${VERSION} -X github.com/vinaycharlie01/argocd-mcp-go/pkg/version.GitCommit=${GIT_COMMIT} -X github.com/vinaycharlie01/argocd-mcp-go/pkg/version.Commit=${GIT_COMMIT}" \
    -o /out/argocd-mcp-go ./cmd/server
RUN cp /out/argocd-mcp-go /out/devops-mcp

# Runs over stdio: start with `docker run -i` from the MCP client.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/argocd-mcp-go /usr/local/bin/argocd-mcp-go
COPY --from=build /out/devops-mcp /usr/local/bin/devops-mcp
ENV LOG_FORMAT=json
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/argocd-mcp-go"]
