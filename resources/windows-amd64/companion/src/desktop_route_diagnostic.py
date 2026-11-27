"""Fixed route failure metadata; never persist exception text or remote fields."""
REASONS = frozenset('invalid-episode invalid-time invalid-context invalid-device invalid-agent login-required encoding-changed tls-verification-required upstream-http upstream-empty upstream-rejected invalid-model transport-or-response response-limit empty-response http-rejected service-rejected device-unavailable invalid-installation-pair unsupported-codec recovery-cooldown'.split())
STAGES = frozenset(('registration', 'request-preparation', 'media', 'model'))


def failure_summary(error):
    reason = getattr(error, 'reason', None)
    result = {'reason': reason if isinstance(reason, str) and reason in REASONS else 'unknown'}
    stage = getattr(error, 'stage', None)
    if isinstance(stage, str) and stage in STAGES:
        result['stage'] = stage
    numbers = getattr(error, 'diagnostic', None)
    if isinstance(numbers, dict):
        for key, maximum in (('http_status', 599), ('body_bytes', 2 * 1024 * 1024), ('code', 2147483647)):
            value = numbers.get(key)
            minimum = 100 if key == 'http_status' else 0
            if type(value) is int and minimum <= value <= maximum:
                result[key] = value
    return result
