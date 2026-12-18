from datetime import UTC, datetime
from enum import StrEnum

from pydantic import BaseModel, Field, computed_field


def _utc_now() -> datetime:
    return datetime.now(UTC)


class UserRole(StrEnum):
    """Defines the allowed values for the user's role."""

    USER = "user"
    PREMIUM_USER = "premium_user"
    ADMIN = "admin"


ROLE_LIMITS: dict[UserRole, int] = {
    UserRole.USER: 50,
    UserRole.PREMIUM_USER: 250,
    UserRole.ADMIN: 1000,
}


class User(BaseModel):
    user_id: int
    username: str | None = None
    role: UserRole = UserRole.USER
    request_count: int = 0
    total_requests_lifetime: int = 0
    created_at: datetime = Field(default_factory=_utc_now)
    updated_at: datetime = Field(default_factory=_utc_now)

    @computed_field
    @property
    def daily_limit(self) -> int:
        """Looks up the daily limit based on the user's role."""
        return ROLE_LIMITS.get(self.role, ROLE_LIMITS[UserRole.USER])


class Chat(BaseModel):
    chat_id: int
    chat_name: str | None = None
    chat_username: str | None = None
    message_count: int = 0
    created_at: datetime = Field(default_factory=_utc_now)
    updated_at: datetime = Field(default_factory=_utc_now)
