import time


class AntiFloodLimiter:
    def __init__(self, rate_limit: float = 5.0) -> None:
        self.rate_limit = rate_limit
        self.users_last_request: dict[int, float] = {}

    def is_limited(self, user_id: int) -> bool:
        now = time.time()
        last_request_time = self.users_last_request.get(user_id)
        if last_request_time is not None and (now - last_request_time) < self.rate_limit:
            return True
        self.users_last_request[user_id] = now
        return False
