from __future__ import annotations

from dataclasses import dataclass, field
from datetime import UTC, datetime
from enum import StrEnum
from typing import Any


def _utc_now() -> datetime:
    return datetime.now(UTC)


def _parse_datetime(value: Any) -> datetime:
    if isinstance(value, datetime):
        return value if value.tzinfo is not None else value.replace(tzinfo=UTC)
    if isinstance(value, str):
        return datetime.fromisoformat(value.replace("Z", "+00:00"))
    return _utc_now()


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


@dataclass(slots=True)
class User:
    user_id: int
    username: str | None = None
    role: UserRole = UserRole.USER
    request_count: int = 0
    total_requests_lifetime: int = 0
    created_at: datetime = field(default_factory=_utc_now)
    updated_at: datetime = field(default_factory=_utc_now)

    @property
    def daily_limit(self) -> int:
        """Looks up the daily limit based on the user's role."""
        return ROLE_LIMITS.get(self.role, ROLE_LIMITS[UserRole.USER])

    def to_dict(self) -> dict[str, Any]:
        return {
            "user_id": self.user_id,
            "username": self.username,
            "role": self.role.value,
            "request_count": self.request_count,
            "total_requests_lifetime": self.total_requests_lifetime,
            "created_at": self.created_at,
            "updated_at": self.updated_at,
            "daily_limit": self.daily_limit,
        }

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> User:
        raw_role = data.get("role", UserRole.USER.value)
        try:
            role = UserRole(raw_role)
        except ValueError:
            role = UserRole.USER
        return cls(
            user_id=int(data["user_id"]),
            username=data.get("username"),
            role=role,
            request_count=int(data.get("request_count", 0)),
            total_requests_lifetime=int(data.get("total_requests_lifetime", 0)),
            created_at=_parse_datetime(data.get("created_at")),
            updated_at=_parse_datetime(data.get("updated_at")),
        )


@dataclass(slots=True)
class Chat:
    chat_id: int
    chat_name: str | None = None
    chat_username: str | None = None
    message_count: int = 0
    created_at: datetime = field(default_factory=_utc_now)
    updated_at: datetime = field(default_factory=_utc_now)

    def to_dict(self) -> dict[str, Any]:
        return {
            "chat_id": self.chat_id,
            "chat_name": self.chat_name,
            "chat_username": self.chat_username,
            "message_count": self.message_count,
            "created_at": self.created_at,
            "updated_at": self.updated_at,
        }

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> Chat:
        return cls(
            chat_id=int(data["chat_id"]),
            chat_name=data.get("chat_name"),
            chat_username=data.get("chat_username"),
            message_count=int(data.get("message_count", 0)),
            created_at=_parse_datetime(data.get("created_at")),
            updated_at=_parse_datetime(data.get("updated_at")),
        )
