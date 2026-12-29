#!/usr/bin/env bash
# Instala bot-paper (solo paper: sin claves, sin ordenes). Uso: sudo ./instalar.sh   |   sudo ./instalar.sh borrar
set -euo pipefail
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { echo "Correlo con sudo"; exit 1; }
if [ "${1:-}" = borrar ]; then
  systemctl disable --now bot-paper.service bot-paper-diario.timer bot-paper-controlar.timer 2>/dev/null || true
  rm -f /etc/systemd/system/bot-paper.service /etc/systemd/system/bot-paper@.service /etc/systemd/system/bot-paper-{diario,controlar}.timer /usr/local/bin/bot-paper
  systemctl daemon-reload
  echo "Listo. Quedan los datos en /var/lib/bot-paper y la configuracion en /etc/bot-paper.env"
  exit 0
fi
case "$(uname -m)" in
  x86_64) b=bot-paper-amd64 ;;
  aarch64|arm64) b=bot-paper-arm64 ;;
  *) echo "Procesador no soportado: $(uname -m)"; exit 1 ;;
esac
command -v systemctl >/dev/null || { echo "Este sistema no usa systemd"; exit 1; }
install -m 755 "$b" /usr/local/bin/bot-paper
if [ ! -f /etc/bot-paper.env ]; then
  printf 'TELEGRAM_TOKEN=\nTELEGRAM_CHAT=\n' > /etc/bot-paper.env
fi
chown root:root /etc/bot-paper.env; chmod 600 /etc/bot-paper.env
cat > /etc/systemd/system/bot-paper@.service <<'U'
[Unit]
Description=bot-paper %i (plata ficticia)
Wants=network-online.target
After=network-online.target
[Service]
Type=oneshot
ExecStart=/usr/local/bin/bot-paper %i
EnvironmentFile=/etc/bot-paper.env
Environment=BOT_DIR=/var/lib/bot-paper
DynamicUser=yes
User=bot-paper
StateDirectory=bot-paper
StateDirectoryMode=0700
TimeoutStartSec=10min
ProtectHome=yes
PrivateDevices=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
CapabilityBoundingSet=
MemoryMax=256M
U
cat > /etc/systemd/system/bot-paper-diario.timer <<'U'
[Unit]
Description=bot-paper: revision diaria (21:05 de Argentina, con reintentos)
[Timer]
OnCalendar=*-*-* 00:05:00 UTC
OnCalendar=*-*-* 00:25:00 UTC
OnCalendar=*-*-* 00:55:00 UTC
Persistent=true
Unit=bot-paper@diario.service
[Install]
WantedBy=timers.target
U
cat > /etc/systemd/system/bot-paper-controlar.timer <<'U'
[Unit]
Description=bot-paper: control de stops cada hora
[Timer]
OnCalendar=*-*-* *:35:00 UTC
Unit=bot-paper@controlar.service
[Install]
WantedBy=timers.target
U
cat > /etc/systemd/system/bot-paper.service <<'U'
[Unit]
Description=bot-paper: intradia y comandos de Telegram, siempre prendido (plata ficticia)
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=0
[Service]
ExecStart=/usr/local/bin/bot-paper escuchar
Restart=always
RestartSec=10
EnvironmentFile=/etc/bot-paper.env
Environment=BOT_DIR=/var/lib/bot-paper
DynamicUser=yes
User=bot-paper
StateDirectory=bot-paper
StateDirectoryMode=0700
ProtectHome=yes
PrivateDevices=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
CapabilityBoundingSet=
MemoryMax=256M
[Install]
WantedBy=multi-user.target
U
systemctl daemon-reload
systemctl enable bot-paper.service
systemctl restart bot-paper.service
systemctl enable --now bot-paper-diario.timer bot-paper-controlar.timer
echo "Instalado. Prueba sin guardar nada:"
BOT_DIR=/var/lib/bot-paper /usr/local/bin/bot-paper simular || echo "No pudo leer los precios: pasame el mensaje de arriba"
systemctl list-timers 'bot-paper*' --no-pager
sleep 8
if systemctl is-active --quiet bot-paper.service; then echo "OK: bot-paper esta prendido 24/7"; else echo "El servicio no arranco:"; fi
journalctl -u bot-paper.service -n 8 --no-pager
grep -q '^TELEGRAM_TOKEN=.' /etc/bot-paper.env && grep -q '^TELEGRAM_CHAT=.' /etc/bot-paper.env || echo "Falta Telegram: completa /etc/bot-paper.env y corre: sudo systemctl restart bot-paper"
