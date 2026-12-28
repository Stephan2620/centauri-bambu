#!/usr/bin/env bash
# Installs the real service, prints on the fake printer through it, and removes it again.
# Only for throw-away machines: it changes the settings of an installed bridge.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ "$(uname)" = Linux ]; then
  sudo loginctl enable-linger "$USER" # gives the runner a user session, like a desktop login
  XDG_RUNTIME_DIR="/run/user/$(id -u)"
  export XDG_RUNTIME_DIR
  timeout 30 bash -c 'until systemctl --user list-units >/dev/null 2>&1; do sleep 1; done'
fi

mkdir -p dist
go build -o dist/ . ./cmd/fakeprinter
dist/fakeprinter -port 13030 &
trap 'kill %1' EXIT

dist/centauri-bambu install | tee dist/install.txt
settings=$(sed -n 's/^Settings: //p' dist/install.txt)
program=$(sed -n 's/^Program: *//p' dist/install.txt)
log=$(sed -n 's/^Log: *//p' dist/install.txt)
cat > "$settings" <<'JSON'
{"port": 17300, "plate": "textured", "bed_leveling": true, "printer_port": 13030, "upload_ports": [13030]}
JSON
echo "== update, now with an address"
dist/centauri-bambu install 127.0.0.1

curl=(curl --silent --show-error --fail-with-body --retry 10 --retry-all-errors --retry-delay 1)
"${curl[@]}" http://127.0.0.1:17300/api/version || { cat "$log"; exit 1; }
printf '; filament: 1\n; filament_type = PLA\n; filament_colour = #FF0000\n; printer_model = Elegoo Centauri Carbon\nT0\nG28\n' > dist/cube.gcode
curl --silent --show-error --fail-with-body -F print=true -F path= -F file=@dist/cube.gcode http://127.0.0.1:17300/api/files/local || { cat "$log"; exit 1; }
dist/centauri-bambu status | tee dist/status.txt
grep -q 'File: cube.gcode' dist/status.txt
if [ "$(uname)" = Linux ]; then
  test -e ~/.config/systemd/user/default.target.wants/centauri-bambu.service # starts at login
fi

dist/centauri-bambu uninstall
if [ -e "$program" ]; then
  echo "the program is still there after uninstall"
  exit 1
fi
if curl --silent --max-time 5 http://127.0.0.1:17300/; then
  echo "the bridge still answers after uninstall"
  exit 1
fi
echo "service test passed"
