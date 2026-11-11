# OpenTelemetry TLS & Mutual TLS (mTLS) Security Guide

When your Go application (metrics/traces emitter) and Jaeger Collector run on separate servers across a network or cloud VPC, network communication over gRPC (`:4317`) must be encrypted and authenticated with **TLS** or **mTLS**.

This guide explains:
1. **Architecture & Trust Models** (One-Way Server TLS vs Mutual TLS).
2. **Generating TLS Certificates** (Automated script & manual OpenSSL steps with Subject Alternative Names).
3. **Configuring Jaeger v2 Collector** (Server-side certificate loading).
4. **Configuring the Go Application SDK** (Client-side via Code and Environment Variables).
5. **Troubleshooting & Production Best Practices**.

---

## 🏗️ Architecture: Two Security Models

```mermaid
flowchart TD
    subgraph Model1 ["Model 1: One-Way TLS (Standard Server Authentication)"]
        G1["Go App (Client)"] -->|1. Connects with TLS| J1["Jaeger Collector (Server)"]
        J1 -.->|2. Sends server.crt| G1
        G1 -.->|3. Verifies server.crt against ca.crt| G1
    end

    subgraph Model2 ["Model 2: Mutual TLS / mTLS (Two-Way Authentication)"]
        G2["Go App (Client)"] -->|1. Connects with TLS| J2["Jaeger Collector (Server)"]
        J2 -.->|2. Sends server.crt| G2
        G2 -.->|3. Verifies server.crt against ca.crt| G2
        G2 -.->|4. Sends client.crt to Jaeger| J2
        J2 -.->|5. Verifies client.crt against client_ca_file| J2
    end
```

| Feature | One-Way TLS (Server Auth) | Mutual TLS (mTLS) |
|---|---|---|
| **Encryption in Transit** | ✅ Yes (AES-GCM / ChaCha20) | ✅ Yes (AES-GCM / ChaCha20) |
| **Server Authentication** | ✅ Client verifies Jaeger is authentic | ✅ Client verifies Jaeger is authentic |
| **Client Authentication** | ❌ Any client on the network can connect | ✅ Only clients holding a valid `client.crt` can connect |
| **Complexity** | Low | Medium |
| **Recommended Use** | Standard internal VPC or behind API gateway | Zero-trust networks, cross-cloud, PCI-DSS, HIPAA |

---

## 🔐 1. Generating Certificates

### Option A: Using the Automated Script
We provide a helper script [`scripts/generate-certs.sh`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/scripts/generate-certs.sh):

```bash
# Syntax: ./scripts/generate-certs.sh <output_dir> <server_hostname> <server_ip>
./scripts/generate-certs.sh ./certs jaeger.internal.mycompany.com 10.0.0.5
```

This creates:
- `ca.crt` & `ca.key`: Root Certificate Authority.
- `server.crt` & `server.key`: Jaeger Collector certificate with SAN (`jaeger.internal.mycompany.com`, `localhost`, `10.0.0.5`, `127.0.0.1`).
- `client.crt` & `client.key`: Go client certificate for mTLS.

---

### Option B: Manual OpenSSL Commands

#### 1. Generate Root CA
```bash
openssl req -x509 -newkey rsa:4096 -days 365 -nodes \
  -keyout ca.key -out ca.crt \
  -subj "/CN=Jaeger-OTel-Root-CA"
```

#### 2. Generate Jaeger Server Certificate (with SAN)
> [!IMPORTANT]
> The Go gRPC client strictly enforces Subject Alternative Names (SAN). If your certificate only specifies Common Name (CN) without SAN, connection will fail with `x509: certificate relies on legacy Common Name field`.

Create `server-ext.cnf`:
```ini
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = @alt_names

[alt_names]
DNS.1 = jaeger.internal.mycompany.com
DNS.2 = localhost
IP.1 = 10.0.0.5
IP.2 = 127.0.0.1
```

Generate and sign the server certificate:
```bash
openssl req -newkey rsa:2048 -nodes \
  -keyout server.key -out server.csr \
  -subj "/CN=jaeger.internal.mycompany.com"

openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out server.crt -days 365 -extfile server-ext.cnf
```

#### 3. Generate Go Client Certificate (for mTLS only)
Create `client-ext.cnf`:
```ini
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth
```

Generate and sign the client certificate:
```bash
openssl req -newkey rsa:2048 -nodes \
  -keyout client.key -out client.csr \
  -subj "/CN=otel-go-client"

openssl x509 -req -in client.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out client.crt -days 365 -extfile client-ext.cnf
```

---

## ⚙️ 2. Configuring Jaeger Collector (Server Side)

Update the `receivers.otlp.protocols.grpc.tls` block in [`jaeger-v2-local.yaml`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/jaeger-v2-local.yaml):

```yaml
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: "0.0.0.0:4317"
        tls:
          # Server certificate & private key
          cert_file: /etc/jaeger/certs/server.crt
          key_file: /etc/jaeger/certs/server.key
          min_version: "1.2" # or "1.3"

          # -------------------------------------------------------------
          # MUTUAL TLS (mTLS) ONLY:
          # If client_ca_file is configured, Jaeger will reject any client
          # that does NOT present a valid certificate signed by this CA.
          # -------------------------------------------------------------
          client_ca_file: /etc/jaeger/certs/ca.crt

          # Hot-reload certificates without restarting Jaeger:
          reload_interval: 5m
```

---

## 🚀 3. Configuring the Go Application (Client Side)

### Method A: Zero Code Changes (Environment Variables)
The OpenTelemetry Go SDK natively recognizes standard TLS environment variables:

```bash
# 1. Target endpoint (using domain matching the SAN)
export OTEL_EXPORTER_OTLP_ENDPOINT="https://jaeger.internal.mycompany.com:4317"
export OTEL_EXPORTER_OTLP_PROTOCOL="grpc"

# 2. Enable TLS (insecure=false)
export OTEL_EXPORTER_OTLP_INSECURE="false"

# 3. Path to trusted Root CA (validates Jaeger's server.crt)
export OTEL_EXPORTER_OTLP_CERTIFICATE="/path/to/ca.crt"

# 4. (For Mutual TLS only) Client certificate & private key:
export OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE="/path/to/client.crt"
export OTEL_EXPORTER_OTLP_CLIENT_KEY="/path/to/client.key"
```

---

### Method B: Programmatically via Code

In [`internal/telemetry/telemetry.go`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/internal/telemetry/telemetry.go), the telemetry setup dynamically constructs `credentials.TransportCredentials`:

```go
package main

import (
	"context"
	"log"

	"github.com/sarthak/opentelemetry-tutorial/internal/telemetry"
)

func main() {
	ctx := context.Background()

	// 1. One-Way TLS (Validates Jaeger server via CA)
	cfg := telemetry.Config{
		ServiceName:  "order-service",
		OTLPEndpoint: "jaeger.internal.mycompany.com:4317",
		Insecure:     false,
		CACertPath:   "/etc/ssl/certs/ca.crt", // Custom internal CA
	}

	// 2. Mutual TLS / mTLS (Server + Client Authentication)
	cfgMTLS := telemetry.Config{
		ServiceName:    "order-service",
		OTLPEndpoint:   "jaeger.internal.mycompany.com:4317",
		Insecure:       false,
		CACertPath:     "/etc/ssl/certs/ca.crt",     // Validates Jaeger
		ClientCertPath: "/etc/ssl/certs/client.crt", // Authenticates Go App
		ClientKeyPath:  "/etc/ssl/certs/client.key",
	}

	// 3. Public CA (Let's Encrypt / AWS ACM / DigiCert)
	// Omit CACertPath; the Go runtime will automatically use the OS root CA bundle.
	cfgPublic := telemetry.Config{
		ServiceName:  "order-service",
		OTLPEndpoint: "telemetry.prod.mycompany.com:4317",
		Insecure:     false,
	}

	shutdown, err := telemetry.Setup(ctx, cfg)
	if err != nil {
		log.Fatalf("Failed to initialize telemetry: %v", err)
	}
	defer shutdown(ctx)
}
```

---

## 🌐 4. Enabling TLS for the Jaeger Web UI (:16686)

You can enable TLS for the Jaeger Web UI either **natively in Jaeger** or via **TLS Termination at a Reverse Proxy**.

### Approach A: Native HTTPS in Jaeger v2 (`jaeger-v2-local.yaml`)
Under the `jaeger_query.http` extension block, add a `tls` section:

```yaml
extensions:
  jaeger_query:
    base_path: "${env:JAEGER_BASE_PATH:-/}"
    storage:
      traces: local_badger
    http:
      endpoint: "0.0.0.0:16686"
      tls:
        cert_file: /etc/jaeger/certs/server.crt
        key_file: /etc/jaeger/certs/server.key
        min_version: "1.2" # or "1.3"
        reload_interval: 5m # Auto-reload rotated certificates without restarting

        # Optional: Require client certificate (mTLS) to access the Web UI
        # client_ca_file: /etc/jaeger/certs/ca.crt
```
Once configured, the browser accesses the UI directly over HTTPS:
`https://jaeger.internal.mycompany.com:16686` (or `https://...:16686/jaeger` if `base_path` is set).

---

### Approach B: TLS Termination at the Reverse Proxy (Recommended for Production)
When running behind a reverse proxy (NGINX, Caddy, Traefik, AWS ALB), it is standard practice to terminate TLS at the proxy on port `443`:

```mermaid
flowchart LR
    Browser["User Browser"] -->|HTTPS :443 (Let's Encrypt / Public TLS)| Proxy["Reverse Proxy<br/>(NGINX / Caddy / Traefik)"]
    Proxy -->|HTTP :16686 (Private Network / VPC)| Jaeger["Jaeger Web UI"]
```

#### Why TLS Termination at the Proxy is Recommended:
1. **Automated Certificates**: Proxies like Caddy and Traefik automatically manage and renew Let's Encrypt certificates.
2. **Access Control / Auth**: The Jaeger UI does **not** have built-in user authentication (no login screen). Terminating at the proxy allows you to layer OAuth2-Proxy, Okta, HTTP Basic Auth, or LDAP in front of Jaeger.
3. **Standard Port**: Users visit `https://example.com/jaeger` on standard port 443 without needing custom firewall openings for `:16686`.

#### NGINX HTTPS Reverse Proxy Example:
```nginx
server {
    listen 443 ssl http2;
    server_name observability.mycompany.com;

    ssl_certificate /etc/letsencrypt/live/observability.mycompany.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/observability.mycompany.com/privkey.pem;

    # Optional: Basic Auth or OAuth2-Proxy
    # auth_basic "Restricted Access";
    # auth_basic_user_file /etc/nginx/.htpasswd;

    location /jaeger {
        proxy_pass http://localhost:16686; # NO trailing slash!
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

---

## 🛠️ 5. Verification and Testing

### 1. Test TLS Connection using `grpcurl`
You can test the Jaeger gRPC receiver from the Go server before launching the Go app:

```bash
# One-Way TLS Test:
grpcurl -cacert ./certs/ca.crt jaeger.internal.mycompany.com:4317 list

# Mutual TLS (mTLS) Test:
grpcurl -cacert ./certs/ca.crt \
  -cert ./certs/client.crt \
  -key ./certs/client.key \
  jaeger.internal.mycompany.com:4317 list
```
If configured correctly, `grpcurl` will return available services:
```text
opentelemetry.proto.collector.trace.v1.TraceService
opentelemetry.proto.collector.metrics.v1.MetricsService
```

---

## ⚠️ 5. Common Troubleshooting Issues

### Error 1: `x509: certificate is valid for ..., not ...`
* **Cause**: The hostname or IP in `OTLPEndpoint` does not match any entry in the certificate's SAN (Subject Alternative Name).
* **Fix**: Re-issue `server.crt` with the correct DNS/IP in SAN, or pass `ServerNameOverride` in [`telemetry.Config`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/internal/telemetry/telemetry.go#L44) for testing.

### Error 2: `rpc error: code = Unavailable desc = connection error: desc = "transport: authentication handshake failed: remote error: tls: bad certificate"`
* **Cause in mTLS**: Jaeger's `client_ca_file` could not verify the client's `client.crt` (or client did not send one).
* **Fix**: Ensure both `client.crt` and `server.crt` are signed by the same Root CA or that Jaeger's `client_ca_file` contains the client's CA.

### Error 3: Certificate Rotation without Downtime
* **Fix**: In `jaeger-v2-local.yaml`, set `reload_interval: 1m` under `tls:`. Jaeger monitors changes to `server.crt` and `server.key` on disk and automatically reloads them without dropping existing connections.
