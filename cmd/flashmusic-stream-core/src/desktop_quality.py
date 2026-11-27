"""Pure metadata selection for desktop playback; no media or network access."""
import re


def _positive_int(value):
    # API numbers may be decimal strings. Reject bool, fractional and signed data.
    if isinstance(value, int) and not isinstance(value, bool):
        return max(value, 0)
    if isinstance(value, str) and re.fullmatch(r"[0-9]{1,16}", value.strip()):
        return int(value.strip())
    return 0


def _metadata(track):
    meta = track.get("video_meta")
    return meta if isinstance(meta, dict) else {}


def desktop_track_compatible(track):
    """Exclude the observed ByteVC2 format unsupported by our bundled decoder.

    Keep absent/other codec metadata on the existing path; do not guess that a
    missing declaration means an unplayable track or lower its resolution.
    """
    if not isinstance(track, dict):
        return False
    codec = _metadata(track).get("codec_type")
    return not (isinstance(codec, str) and codec.strip().lower() in ("bytevc2", "bvc2"))


def _definition(meta):
    value = meta.get("definition")
    return value.strip().lower() if isinstance(value, str) else ""


def _resolution(meta):
    width, height = (_positive_int(meta.get(key)) for key in ("vwidth", "vheight"))
    if width and height:
        # Short edge makes 1080x1920 portrait and 1920x1080 landscape comparable.
        return min(width, height)
    match = re.fullmatch(r"([0-9]{3,4})p?", _definition(meta))
    return int(match[1]) if match else 0


def choose_desktop_track(tracks):
    """Choose known resolution first, bytes second; retain input order on ties.

    Missing dimensions fall back to a numeric definition; entirely unknown
    resolutions fall back to size. This is not a perceptual-quality assessment.
    Return the existing selector's (track, definition, fallback) tuple contract.
    """
    candidates = [track for track in (tracks or []) if desktop_track_compatible(track)]
    if not candidates:
        return None, None, False
    selected = max(candidates, key=lambda track: (
        _resolution(_metadata(track)), _positive_int(_metadata(track).get("size"))))
    meta = _metadata(selected)
    definition = _definition(meta)
    if not definition and (resolution := _resolution(meta)):
        definition = f"{resolution}p"
    return selected, definition, False
