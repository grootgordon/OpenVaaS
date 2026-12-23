#!/bin/sh
# Build the four distributions in isolated directories. No publication or keys.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/openvaas-packages.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT INT TERM
OUT="$ROOT/bin/sdk"
mkdir -p "$WORK/go" "$WORK/python/openvaas" "$WORK/typescript" "$WORK/classes" "$WORK/dist"
export COPYFILE_DISABLE=1
cd "$ROOT"

echo "==> Go module"
cp sdk/go/go.mod sdk/go/*.go LICENSE "$WORK/go/"
(cd "$WORK/go" && go test ./...)
tar -czf "$WORK/dist/openvaas-go.tar.gz" -C "$WORK" go

echo "==> Java 11 JAR"
find sdk/java/src/main/java -name '*.java' ! -path '*/smoke/*' >"$WORK/java-sources"
javac -encoding UTF-8 --release 11 -d "$WORK/classes" @"$WORK/java-sources"
jar --create --file "$WORK/dist/openvaas-java.jar" -C "$WORK/classes" . -C "$ROOT" LICENSE

echo "==> Python wheel"
cp sdk/python/pyproject.toml LICENSE "$WORK/python/"
cp sdk/python/openvaas/*.py "$WORK/python/openvaas/"
python3 -m pip wheel --disable-pip-version-check --no-deps --wheel-dir "$WORK/dist" "$WORK/python"

echo "==> TypeScript and JavaScript npm package"
cp sdk/typescript/package*.json sdk/typescript/tsconfig.json "$WORK/typescript/"
cp -R sdk/typescript/src "$WORK/typescript/"
(cd "$WORK/typescript" && npm ci --ignore-scripts --no-audit --no-fund && npm pack --silent --pack-destination "$WORK/dist")

# Resolve and load each package outside the source tree.
cd "$WORK"
mkdir consumer
cd consumer
tar -xzf ../dist/openvaas-go.tar.gz
go mod init example.org/video
go mod edit -require=github.com/grootgordon/OpenVaaS/sdk/go@v0.0.0 -replace=github.com/grootgordon/OpenVaaS/sdk/go=./go
cat > main.go <<'GO'
package main
import "github.com/grootgordon/OpenVaaS/sdk/go"
func main() {
    cfg := openvaas.Config{}
    _ = openvaas.NewVODClient(cfg)
    _ = openvaas.NewMPSClient(cfg)
    _ = openvaas.NewIdentityClient(cfg)
    _ = openvaas.NewAdminClient(cfg)
}
GO
go run main.go

cat > Check.java <<'JAVA'
class Check {
    public static void main(String[] args) {
        new com.openvaas.vod.VodClient();
        new com.openvaas.mps.MpsClient();
        new com.openvaas.identity.IdentityClient();
        new com.openvaas.admin.AdminClient();
    }
}
JAVA
javac --release 11 -cp ../dist/openvaas-java.jar Check.java
java -cp .:../dist/openvaas-java.jar Check

python3 -m pip install --disable-pip-version-check --target python --no-index --no-deps ../dist/*.whl
PYTHONPATH="$WORK/consumer/python" python3 -c 'from openvaas import VodClient, MpsClient, AdminClient, IdentityClient, upload_file'

echo '{"name":"consumer","private":true,"type":"module"}' >package.json
npm install --offline --ignore-scripts --no-audit --no-fund ../dist/*.tgz
cat > check.ts <<'TS'
import { VodClient, MpsClient, IdentityClient, AdminClient, uploadFile } from '@openvaas/sdk'
const services = [new VodClient(), new MpsClient(), new IdentityClient(), new AdminClient()]
if (services.length !== 4 || typeof uploadFile !== 'function') throw new Error('incomplete SDK')
TS
../typescript/node_modules/.bin/tsc --ignoreConfig --target ES2022 --module NodeNext --strict check.ts
node check.js

# Compute checksums only for the verified files from this build.
python3 - <<'CHECKSUMS'
from hashlib import sha256
from pathlib import Path
dist = Path("../dist")
files = sorted(p for p in dist.iterdir() if p.is_file() and p.name != "SHA256SUMS")
if len(files) != 4:
    raise SystemExit("expected four SDK packages")
(dist / "SHA256SUMS").write_text("".join(f"{sha256(p.read_bytes()).hexdigest()}  {p.name}\n" for p in files))
CHECKSUMS
mkdir -p "$OUT"
cp ../dist/* "$OUT/"
echo "==> SDK packages verified in $OUT"
