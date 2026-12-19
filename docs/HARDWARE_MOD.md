# Hardware Dock, OTG Power & Battery Longevity Guide

Tips for running an old Android tablet, iPad, or e-ink panel permanently as a desk-mounted Cyberdeck HUD.

## 1. Wired USB Mode (`adb reverse`)

For ultra-low latency with zero Wi-Fi interference:

```bash
adb reverse tcp:9443 tcp:9443
```

Then select **USB WIRED (`127.0.0.1:9443`)** inside the Cyberdeck Kiosk APK (or browse directly to `http://127.0.0.1:9443` when `--allow-legacy-http` is explicitly enabled). Remember that `adb reverse` arrives on the Public Network listener and still requires mandatory pairing.

## 2. Simultaneous Power & Data (OTG)

- Older micro-USB tablets (e.g., 2013 Nexus 7, Tab 3) require a powered OTG Y-cable with ID-pin sense resistor or a USB hub with back-power protection to charge while maintaining USB data.
- Modern USB-C tablets support standard PD pass-through hubs cleanly.

## 3. Battery Longevity for Always-On Docks

- Avoid holding lithium cells at 100% / 4.35 V continuously at high brightness.
- Enable **OLED Standby** or automatic dimming via `host_state` (`locked`/`sleeping`) through `window.CyberdeckNative.setBrightness(...)`.
- On rooted Android tablets or Linux SBCs running `cmd/cyberdeck-satellite`, point `--charge-guard-path` at the device's sysfs charging control node (e.g., `/sys/class/power_supply/battery/charging_enabled`) to cap dock charge cycles at 60–80%.
- Keep rear ventilation clear around passive-cooled docks; use **E-Ink / Lite mode** to minimize GPU heat and power draw.
