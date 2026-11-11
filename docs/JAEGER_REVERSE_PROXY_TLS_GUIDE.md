# Running Jaeger Web UI Behind a Remote Reverse Proxy with End-to-End TLS

When your **Reverse Proxy (Server 1)** and **Backend Jaeger Server (Server 2)** run on separate hosts across a network or cloud VPC, network traffic between them must be secured to prevent interception, tampering, or unauthorized bypass.

This guide details the complete configuration for an **End-to-End TLS (Zero Trust)** deployment:
- **Hop 1 (Client to Proxy)**: Public HTTPS over port `443` (signed by Let's Encrypt or public CA).
- **Hop 2 (Proxy to Jaeger)**: Private encrypted HTTPS over port `16686` (signed by internal CA with upstream certificate verification).

---

## 🏗️ Architecture Overview

```mermaid
flowchart LR
    subgraph Users ["User Tier"]
        Browser["User Browser"]
    end

    subgraph Server1 ["Server 1: Reverse Proxy (e.g. 192.168.1.10 / Ingress)"]
        Proxy["Reverse Proxy<br/>(NGINX / Caddy / Traefik)<br/>Port :443"]
        Auth["Auth Layer<br/>(Basic Auth / OAuth2-Proxy)"]
        PublicCert["Public SSL Cert<br/>(Let's Encrypt)"]
        InternalCA["ca.crt<br/>(Trusts Server 2)"]
    end

    subgraph Server2 ["Server 2: Jaeger Backend (e.g. 10.0.0.5)"]
        Jaeger["Jaeger v2 Collector & UI<br/>Port :16686"]
        ServerCert["server.crt + server.key<br/>(SAN: 10.0.0.5 / jaeger.internal)"]
        Storage["Trace Storage<br/>(Badger / ClickHouse)"]
    end

    Browser -->|Hop 1: HTTPS :443| Proxy
    Proxy --> Auth
    Auth -->|Hop 2: Encrypted HTTPS :16686| Jaeger
    Jaeger --> Storage
```

---

## 📋 Security Design Requirements

| Requirement | Implementation | Why |
|---|---|---|
| **Zero Trust Encryption** | Hop 2 uses `https://10.0.0.5:16686` | Encrypts trace data across internal switches/VPC subnets (mandated by SOC 2, HIPAA, PCI-DSS). |
| **Upstream Verification** | Proxy validates Server 2's `server.crt` using `ca.crt` | Prevents Man-in-the-Middle (MitM) and DNS spoofing inside the private network. |
| **Authentication Barrier** | Layered at Server 1 (Proxy) | Jaeger Web UI has **no built-in user login screen**; the proxy must authenticate users. |
| **Firewall Isolation** | Server 2 firewall allows port `16686` **only** from Server 1 | Prevents internal network users from bypassing proxy authentication. |
| **Base Path Routing** | `base_path: /jaeger` | Ensures Jaeger prefixes all static assets (JS, CSS) and API routes correctly. |

---

## 🔐 Step 1: Certificate Management

### A. Server 1 (Public Certificate for Hop 1)
Obtain a standard public certificate for your domain (e.g., `observability.mycompany.com`) using Certbot (Let's Encrypt) or your cloud provider:
```bash
# Files typically stored at:
/etc/letsencrypt/live/observability.mycompany.com/fullchain.pem
/etc/letsencrypt/live/observability.mycompany.com/privkey.pem
```

---

### B. Server 2 (Internal Certificate for Hop 2)
Generate a private certificate authority and server certificate containing Server 2's private IP (`10.0.0.5`) and internal hostname in its Subject Alternative Names (SAN).

You can use the repository's generator script [`scripts/generate-certs.sh`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/scripts/generate-certs.sh):

```bash
# Run on Server 2 (or admin workstation):
./scripts/generate-certs.sh ./certs jaeger-backend.internal 10.0.0.5
```

This generates:
- `ca.crt`: Distribute to Server 1 (`/etc/nginx/certs/ca.crt` or Caddy/Traefik).
- `server.crt` & `server.key`: Install on Server 2 (`/etc/jaeger/certs/`).

---

## ⚙️ Step 2: Configure Server 2 (Backend Jaeger)

In [`jaeger-v2-local.yaml`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/jaeger-v2-local.yaml) on Server 2, configure both **TLS** and **Base Path** under `jaeger_query`:

```yaml
extensions:
  # 1. Web UI & Query API Extension
  jaeger_query:
    base_path: /jaeger # Matches reverse proxy path prefix
    storage:
      traces: local_badger
      metrics: prom_backend
    http:
      endpoint: "0.0.0.0:16686"
      tls:
        cert_file: /etc/jaeger/certs/server.crt
        key_file: /etc/jaeger/certs/server.key
        min_version: "1.2"
        reload_interval: 5m # Zero-downtime certificate rotation

        # Optional: Require client cert (mTLS) from Server 1
        # client_ca_file: /etc/jaeger/certs/ca.crt

  # 2. Storage backend
  jaeger_storage:
    backends:
      local_badger:
        badger:
          ephemeral: false
          directories:
            keys: ./bin/badger_data/keys
            values: ./bin/badger_data/values
```

### Server 2 Firewall Rule (Crucial)
Allow incoming traffic to port `16686` **strictly from Server 1's IP** (`192.168.1.10`):

```bash
# Example with UFW (Ubuntu/Debian):
sudo ufw allow from 192.168.1.10 to any port 16686 proto tcp

# Example with firewalld (RHEL/CentOS):
sudo firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="192.168.1.10" port port="16686" protocol="tcp" accept'
sudo firewall-cmd --reload
```

---

## 🌐 Step 3: Configure Server 1 (Reverse Proxy)

### Option A: NGINX Configuration

Place this in `/etc/nginx/sites-available/jaeger.conf`:

```nginx
# Upstream definition pointing to Server 2
upstream jaeger_backend {
    server 10.0.0.5:16686;
    keepalive 32;
}

server {
    listen 443 ssl http2;
    server_name observability.mycompany.com;

    # Public SSL Certificate (Hop 1: User to NGINX)
    ssl_certificate /etc/letsencrypt/live/observability.mycompany.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/observability.mycompany.com/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;

    # -------------------------------------------------------------------------
    # Authentication (Jaeger has no login screen; protect it at the proxy tier)
    # -------------------------------------------------------------------------
    auth_basic "Restricted Observability Portal";
    auth_basic_user_file /etc/nginx/.htpasswd;

    location /jaeger {
        # 1. Forward to Server 2 over HTTPS (NO trailing slash!)
        proxy_pass https://jaeger_backend;

        # 2. Upstream TLS Verification (Hop 2: NGINX to Jaeger)
        proxy_ssl_trusted_certificate /etc/nginx/certs/ca.crt;
        proxy_ssl_verify on;
        proxy_ssl_verify_depth 2;
        proxy_ssl_name jaeger-backend.internal; # Must match SAN in Server 2 cert
        proxy_ssl_server_name on;
        proxy_ssl_session_reuse on;

        # Optional mTLS: Present client cert to Jaeger if required
        # proxy_ssl_certificate     /etc/nginx/certs/proxy-client.crt;
        # proxy_ssl_certificate_key /etc/nginx/certs/proxy-client.key;

        # Standard Proxy Headers
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
    }
}
```

---

### Option B: Caddy Configuration

In `/etc/caddy/Caddyfile`:

```caddyfile
observability.mycompany.com {
    # Optional: Basic Auth
    basic_auth {
        admin $2a$14$Z1qG... # Hashed password
    }

    # Reverse proxy with Upstream TLS verification
    reverse_proxy /jaeger* https://10.0.0.5:16686 {
        transport http {
            tls_trusted_ca_certs /etc/caddy/certs/ca.crt
            tls_server_name jaeger-backend.internal
        }
    }
}
```

---

### Option C: Traefik (Docker / Kubernetes Ingress)

In `traefik_dynamic.yaml`:

```yaml
http:
  routers:
    jaeger-router:
      rule: "Host(`observability.mycompany.com`) && PathPrefix(`/jaeger`)"
      service: jaeger-service
      tls: {}
      middlewares:
        - auth-middleware

  middlewares:
    auth-middleware:
      basicAuth:
        users:
          - "admin:$apr1$xyz..."

  services:
    jaeger-service:
      loadBalancer:
        servers:
          - url: "https://10.0.0.5:16686"
        serversTransport: jaeger-transport

  serversTransports:
    jaeger-transport:
      rootCAs:
        - /etc/traefik/certs/ca.crt
      serverName: jaeger-backend.internal
```

---

### Option D: AWS Application Load Balancer (ALB)
If Server 1 is an AWS ALB:
1. **Target Group**: Set Target type to `IP` or `Instance`, Protocol `HTTPS`, Port `16686`.
2. **Health Check**: Path `/jaeger`, Protocol `HTTPS`, Port `16686`, Status codes `200`.
3. **Listener Rule**: Forward path `/jaeger*` to the Target Group.
4. **Security Group**: The ALB Security Group must be allowed in Server 2's Security Group on port `16686`.

---

## 🛠️ Step 4: Verification and Diagnostics

### 1. Test Server 2 directly from Server 1
Log into Server 1 and test connectivity to Server 2 with `curl` using the internal CA:

```bash
# Expected output: HTTP 200 OK with HTML title <title>Jaeger UI</title>
curl -s -i --cacert /etc/nginx/certs/ca.crt https://10.0.0.5:16686/jaeger | head -n 20
```

### 2. Test End-to-End from External Client
Open your browser and navigate to:
```text
https://observability.mycompany.com/jaeger
```
1. Browser prompts for authentication credentials.
2. The padlock confirms valid public HTTPS.
3. The Jaeger UI loads with all assets (CSS/JS) properly resolved under `/jaeger`.

---

## ⚠️ Troubleshooting Common Pitfalls

| Symptom / Error | Root Cause | Solution |
|---|---|---|
| **`502 Bad Gateway` (SSL Handshake Failed)** | NGINX failed to verify Server 2's certificate against `ca.crt`. | Verify that `proxy_ssl_trusted_certificate` points to the exact CA that signed Server 2's `server.crt`. Check `proxy_ssl_name`. |
| **`x509: certificate is valid for ..., not 10.0.0.5`** | Server 2's certificate is missing `IP:10.0.0.5` or DNS in its SAN. | Re-generate Server 2 certificate with the IP/DNS in SAN using [`scripts/generate-certs.sh`](file:///Users/sarthak/Documents/code/golang/OpenTelemeteryTutorial/scripts/generate-certs.sh). |
| **`404 Not Found` for JS / CSS files** | Trailing slash on `proxy_pass` stripped the `/jaeger` prefix. | Ensure `proxy_pass https://jaeger_backend;` has **NO trailing slash**. |
| **Connection Timed Out** | Server 2 firewall is blocking port `16686`. | Add a firewall rule on Server 2 permitting port `16686` from Server 1's IP. |
