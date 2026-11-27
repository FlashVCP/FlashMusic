"""FlashMusic Standalone Stream Core (Zero-dependency Local V5 Signer).

Runs as a decoupled, standalone helper process without external Python/Hongguo installations.
"""
import argparse
import json
import os
import shutil
import sys
import traceback
from pathlib import Path

# Fix sys.path for bundled and script modes
SCRIPT_DIR = Path(__file__).resolve().parent
SRC_DIR = SCRIPT_DIR / "src"
if SRC_DIR.is_dir():
    sys.path.insert(0, str(SRC_DIR))
    sys.path.insert(0, str(SRC_DIR / "vendor"))
else:
    sys.path.insert(0, str(SCRIPT_DIR))
    sys.path.insert(0, str(SCRIPT_DIR / "vendor"))

# If running as PyInstaller onefile/onedir bundle
MEIPASS = getattr(sys, '_MEIPASS', None)
if MEIPASS:
    bundle_path = Path(MEIPASS)
elif getattr(sys, 'frozen', False):
    bundle_path = Path(sys.executable).resolve().parent
else:
    bundle_path = None

if bundle_path:
    sys.path.insert(0, str(bundle_path))
    sys.path.insert(0, str(bundle_path / "src"))
    sys.path.insert(0, str(bundle_path / "vendor"))
    sys.path.insert(0, str(bundle_path / "src" / "vendor"))
    os.environ['LIBUNICORN_PATH'] = str(bundle_path / "unicorn" / "lib")

# Force-import all modules so PyInstaller statically bundles them
try:
    import phone_account_device
    import phone_sdk_core_v5
    import phone_sdk_session_v5
    import phone_sdk_assets_v5
    import phone_sdk_materials_v5
    import phone_playback_request_v5
    import phone_sdk_recovery_v5
    import phone_sdk_bootstrap_v5
    import phone_sdk_exchange_v5
    import desktop_sdk_player_v5
    import desktop_codec_fallback
    import desktop_fresh_playback
    import desktop_spare_player
    import desktop_video_model
    import desktop_route_diagnostic
    import vendor.TTEncrypt
    import vendor.XGorgon
    import vendor.XLadon
    import vendor.pkcs7_padding
    import unicorn
    import unicorn.arm64_const
    import Crypto
    import Crypto.Cipher.AES
except Exception as import_err:
    pass


def ensure_runtime_environment(data_dir: Path) -> Path:
    data_dir.mkdir(parents=True, exist_ok=True)
    sdk_dir = data_dir / "playback-sdk" / "74332"
    sdk_dir.mkdir(parents=True, exist_ok=True)

    target_so = sdk_dir / "libmetasec_ml.so"
    target_cfg = sdk_dir / "sdk-app-config.encoded"

    if not target_so.is_file() or not target_cfg.is_file():
        # Find asset source
        asset_roots = []
        if MEIPASS:
            asset_roots.append(Path(MEIPASS) / "assets" / "74332")
        asset_roots.append(SCRIPT_DIR / "assets" / "74332")
        asset_roots.append(Path(sys.executable).parent / "assets" / "74332")
        asset_roots.append(Path(r"C:\Users\Administrator\AppData\Roaming\cn.guoban.desktop-companion\playback-sdk\74332"))

        found_src = None
        for root in asset_roots:
            if (root / "libmetasec_ml.so").is_file() and (root / "sdk-app-config.encoded").is_file():
                found_src = root
                break

        if found_src:
            shutil.copy2(found_src / "libmetasec_ml.so", target_so)
            shutil.copy2(found_src / "sdk-app-config.encoded", target_cfg)
        else:
            raise RuntimeError("SDK 74332 assets not found")

    device_dpapi = data_dir / "playback-spare.dpapi"
    if not device_dpapi.is_file():
        from phone_account_device import initialize
        initialize(device_dpapi)

    return data_dir


def main():
    with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
        f.write(f"Args: {sys.argv}\n")
    parser = argparse.ArgumentParser(description="FlashMusic Stream Core")
    parser.add_argument("-vid", "--video-id", required=True, help="Episode Video ID")
    parser.add_argument("-dir", "--data-dir", default="", help="Runtime companion data directory")
    args = parser.parse_args()

    vid = str(args.video_id).strip()
    if not vid:
        print(json.dumps({"code": -1, "error": "empty video id"}), flush=True)
        sys.exit(1)

    if args.data_dir:
        data_dir = Path(args.data_dir).resolve()
    else:
        appdata = os.environ.get("APPDATA") or str(Path.home() / "AppData" / "Roaming")
        data_dir = Path(appdata) / "FlashMusic" / "companion-v5"

    try:
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write("Step 1: ensure_runtime_environment\n")
        ensure_runtime_environment(data_dir)
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write("Step 2: importing Reader\n")
        from desktop_sdk_player_v5 import Reader
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write("Step 3: creating Reader\n")
        reader = Reader(data_dir, allow_initialize=True)
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write(f"Step 4: calling read_model({vid})\n")
        model = reader.read_model(vid)
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write(f"Step 5: model resolved, video count={len(model.get('video_list', []))}\n")
        video_list = model.get("video_list", [])
        if not video_list:
            print(json.dumps({"code": -1, "error": "empty video list"}), flush=True)
            sys.exit(1)
        print(json.dumps({"code": 0, "video_list": video_list}), flush=True)
        sys.exit(0)
    except Exception as exc:
        trace_str = traceback.format_exc()
        with open(r"D:\FlashMusic\.tmp\debug_log.txt", "a") as f:
            f.write(f"EXCEPTION: {exc}\n{trace_str}\n")
        print(json.dumps({"code": -1, "error": str(exc), "trace": trace_str}), flush=True)
        sys.exit(1)


if __name__ == "__main__":
    main()
