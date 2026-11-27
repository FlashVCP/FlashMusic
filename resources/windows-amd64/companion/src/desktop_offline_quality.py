"""Persistent offline media identity; old entries retain their original path."""
QUALITIES = ('auto', '1080p', '720p', '540p', '480p', '360p')


def validate_quality(value):
    if not isinstance(value, str) or value not in QUALITIES:
        raise ValueError('Invalid offline quality')
    return value


def quality_key(entry):
    value = validate_quality(entry.get('quality', 'auto'))
    return 'desktop-resolution-v1' if value == 'auto' else 'player-' + value
