import os
from PIL import Image

src_img_path = r"C:\Users\Administrator\.gemini\antigravity\brain\44ee1dd5-e13b-4350-8bc8-daa5ef056f18\.user_uploaded\media_1794309344537_781fd3dc.jpg"

img = Image.open(src_img_path).convert("RGBA")
print(f"Source image loaded: {img.size}, format: {img.format}")

# 1. 目标路径列表
# FlashMusic
flashmusic_paths = {
    "png": [
        r"D:\FlashMusic\resources\icon.png",
        r"D:\FlashMusic\resources\icon-dev.png",
        r"D:\FlashMusic\resources\logo-color.png",
        r"D:\FlashMusic\internal\app\brand\icon.png",
        r"D:\FlashMusic\internal\app\brand\logo.png",
        r"D:\FlashMusic\website\public\icon.png",
    ],
    "ico": [
        r"D:\FlashMusic\resources\app.ico",
        r"D:\FlashMusic\resources\icon.ico",
        r"D:\FlashMusic\resources\FlashMusic.ico",
    ],
    "vcp_frontend": [
        r"D:\vcp\frontend\public\assets\flashvcp-cloud-logo-mark-v1.png",
    ]
}

# 2. 导出高质量 PNG (1024x1024 或保持原高分辨率)
for p in flashmusic_paths["png"]:
    os.makedirs(os.path.dirname(p), exist_ok=True)
    img.save(p, format="PNG", optimize=True)
    print(f"Updated PNG: {p}")

# 3. 导出包含全套 Windows 图标分辨率的 ICO (16, 24, 32, 48, 64, 128, 256)
ico_sizes = [(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]
for p in flashmusic_paths["ico"]:
    os.makedirs(os.path.dirname(p), exist_ok=True)
    img.save(p, format="ICO", sizes=ico_sizes)
    print(f"Updated ICO: {p}")

for p in flashmusic_paths["vcp_frontend"]:
    if os.path.exists(os.path.dirname(p)):
        img.save(p, format="PNG", optimize=True)
        print(f"Updated VCP frontend logo: {p}")

print("All logos and icons successfully replaced!")
