#!/bin/sh
# Provision an Ubuntu 24.04 arm64 guest for the editor's Linux tests:
# Go (the version go.mod's toolchain uses), Gio's cgo build deps, and the
# display stack (Xvfb, Mesa llvmpipe/lavapipe, xdotool, ImageMagick import),
# and for the embedded-view tests (embed.sh): Fyne/GLFW's GL headers, openbox
# (a small reparenting EWMH window manager), headless sway with XWayland and
# grim (Wayland screenshots), and a D-Bus session daemon.
# Runs as root. Idempotent; scripts/vm re-runs it when this file changes. Used by both the Lima definition and the
# container recipe, so the two runners provision the same guest.
set -eu

GO_VERSION=1.26.5
GO_SHA256=fe4789e92b1f33358680864bbe8704289e7bb5fc207d80623c308935bd696d49

export DEBIAN_FRONTEND=noninteractive
APT="-o Acquire::Retries=5 -o Acquire::http::Timeout=30"
apt-get $APT update -q
apt-get $APT install -y -q --no-install-recommends \
	ca-certificates curl tar git gcc libc6-dev pkg-config \
	libwayland-dev libx11-dev libx11-xcb-dev libxtst-dev libxkbcommon-dev libxkbcommon-x11-dev \
	libegl-dev libgles-dev libxcursor-dev libxfixes-dev libvulkan-dev libffi-dev \
	xvfb xauth x11-utils xdotool imagemagick \
	libegl1 libgles2 libgl1-mesa-dri libegl-mesa0 mesa-vulkan-drivers \
	libxrandr-dev libxinerama-dev libxi-dev libxxf86vm-dev libgl-dev \
	fontconfig fonts-dejavu-core procps sudo \
	libgl1-mesa-dev x11-xserver-utils openbox sway xwayland grim dbus-daemon
apt-get clean
rm -rf /var/lib/apt/lists/*

if ! /usr/local/go/bin/go version 2>/dev/null | grep -q "go$GO_VERSION "; then
	tmp=$(mktemp -d)
	curl -fsSL -o "$tmp/go.tgz" "https://go.dev/dl/go$GO_VERSION.linux-arm64.tar.gz"
	echo "$GO_SHA256  $tmp/go.tgz" | sha256sum -c -
	rm -rf /usr/local/go
	tar -C /usr/local -xzf "$tmp/go.tgz"
	rm -rf "$tmp"
fi
ln -sf /usr/local/go/bin/go /usr/local/bin/go
ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
mkdir -p /work
chmod 1777 /work
# Tests run as an ordinary user (root would pass permission checks that tests
# expect to fail); risky tests use passwordless sudo. Lima already has both.
if id ubuntu >/dev/null 2>&1 && [ ! -e /etc/sudoers.d/doctalk-testrig ]; then
	echo 'ubuntu ALL=(ALL) NOPASSWD:ALL' >/etc/sudoers.d/doctalk-testrig
	chmod 440 /etc/sudoers.d/doctalk-testrig
fi
