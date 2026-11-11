#!/usr/bin/env bash
# ==============================================================================
# Script to generate TLS certificates for Jaeger (Server) and Go SDK (Client)
# Generates Root CA, Server Certificate (with SANs), and Client Certificate (mTLS)
# ==============================================================================
set -e

DIR="${1:-./certs}"
SERVER_HOST="${2:-localhost}"
SERVER_IP="${3:-127.0.0.1}"

mkdir -p "${DIR}"
echo "=========================================================="
echo " Generating TLS Certificates for OpenTelemetry & Jaeger"
echo " Directory   : ${DIR}"
echo " Server Host : ${SERVER_HOST}"
echo " Server IP   : ${SERVER_IP}"
echo "=========================================================="

# 1. Certificate Authority (CA)
echo "▶ 1. Generating Root CA..."
openssl req -x509 -newkey rsa:4096 -days 365 -nodes \
  -keyout "${DIR}/ca.key" \
  -out "${DIR}/ca.crt" \
  -subj "/CN=Jaeger-OTel-Root-CA" \
  >/dev/null 2>&1

echo "   ✓ Created ${DIR}/ca.crt and ${DIR}/ca.key"

# 2. Jaeger Server Certificate (with Subject Alternative Names - SAN)
echo "▶ 2. Generating Server Certificate (Jaeger Collector)..."
openssl req -newkey rsa:2048 -nodes \
  -keyout "${DIR}/server.key" \
  -out "${DIR}/server.csr" \
  -subj "/CN=${SERVER_HOST}" \
  >/dev/null 2>&1

cat <<EOF > "${DIR}/server-ext.cnf"
basicConstraints = CA:FALSE
nsCertType = server
keyUsage = nonRepudiation, digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = @alt_names

[alt_names]
DNS.1 = ${SERVER_HOST}
DNS.2 = localhost
IP.1 = ${SERVER_IP}
IP.2 = 127.0.0.1
EOF

openssl x509 -req -in "${DIR}/server.csr" \
  -CA "${DIR}/ca.crt" -CAkey "${DIR}/ca.key" -CAcreateserial \
  -out "${DIR}/server.crt" -days 365 \
  -extfile "${DIR}/server-ext.cnf" \
  >/dev/null 2>&1

rm -f "${DIR}/server.csr" "${DIR}/server-ext.cnf"
echo "   ✓ Created ${DIR}/server.crt (SAN: ${SERVER_HOST}, localhost, ${SERVER_IP}, 127.0.0.1)"

# 3. Client Certificate (for Mutual TLS - mTLS)
echo "▶ 3. Generating Client Certificate (Go Application SDK)..."
openssl req -newkey rsa:2048 -nodes \
  -keyout "${DIR}/client.key" \
  -out "${DIR}/client.csr" \
  -subj "/CN=otel-go-client" \
  >/dev/null 2>&1

cat <<EOF > "${DIR}/client-ext.cnf"
basicConstraints = CA:FALSE
nsCertType = client
keyUsage = nonRepudiation, digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth
EOF

openssl x509 -req -in "${DIR}/client.csr" \
  -CA "${DIR}/ca.crt" -CAkey "${DIR}/ca.key" -CAcreateserial \
  -out "${DIR}/client.crt" -days 365 \
  -extfile "${DIR}/client-ext.cnf" \
  >/dev/null 2>&1

rm -f "${DIR}/client.csr" "${DIR}/client-ext.cnf"
echo "   ✓ Created ${DIR}/client.crt and ${DIR}/client.key"

# Restrict private key permissions
chmod 600 "${DIR}"/*.key
chmod 644 "${DIR}"/*.crt

# Verification
echo "▶ 4. Verifying certificate trust chain..."
openssl verify -CAfile "${DIR}/ca.crt" "${DIR}/server.crt" >/dev/null
openssl verify -CAfile "${DIR}/ca.crt" "${DIR}/client.crt" >/dev/null
echo "   ✓ Both server and client certificates verified successfully against ca.crt."

echo "=========================================================="
echo " TLS Generation Complete!"
echo " Files created in ${DIR}:"
echo "   - ca.crt       : Root Certificate (distribute to Go apps & Jaeger)"
echo "   - ca.key       : Root Private Key (keep secure!)"
echo "   - server.crt   : Jaeger Collector Certificate"
echo "   - server.key   : Jaeger Collector Private Key"
echo "   - client.crt   : Go SDK Client Certificate (for mTLS)"
echo "   - client.key   : Go SDK Client Private Key (for mTLS)"
echo "=========================================================="
