from datetime import UTC, datetime
from os import getenv

from db.client import FirestoreRestClient
from db.models import ROLE_LIMITS, User, UserRole


class UserRepository:
    def __init__(self, client: FirestoreRestClient):
        self.client = client
        collection_name = getenv("USERS_COLLECTION")
        if not collection_name:
            raise ValueError("USERS_COLLECTION environment variable is not set")
        self.collection = collection_name

    async def get_user(self, user_id: int) -> User | None:
        data = await self.client.get_document(self.collection, str(user_id))
        return User.from_dict(data) if data is not None else None

    async def create_user(self, user: User) -> None:
        await self.client.set_document(self.collection, str(user.user_id), user.to_dict())

    async def update_user(self, user: User) -> None:
        await self.client.update_document(self.collection, str(user.user_id), user.to_dict())

    async def delete_user(self, user_id: int) -> None:
        await self.client.delete_document(self.collection, str(user_id))

    async def increment_request_count(self, user_id: int, increment: int = 1) -> None:
        await self.client.commit_increment(
            self.collection,
            str(user_id),
            increments={
                "request_count": increment,
                "total_requests_lifetime": increment,
            },
            set_fields={"updated_at": datetime.now(UTC)},
        )

    async def reset_daily_limit(self, user_id: int) -> None:
        await self.client.update_document(
            self.collection,
            str(user_id),
            {"request_count": 0, "updated_at": datetime.now(UTC)},
        )

    async def set_daily_limit(self, user_id: int, daily_limit: int) -> None:
        await self.client.update_document(
            self.collection,
            str(user_id),
            {"daily_limit": daily_limit, "updated_at": datetime.now(UTC)},
        )

    async def set_role(self, user_id: int, role: UserRole) -> None:
        await self.client.update_document(
            self.collection,
            str(user_id),
            {
                "role": role.value,
                "daily_limit": ROLE_LIMITS.get(role, ROLE_LIMITS[UserRole.USER]),
                "updated_at": datetime.now(UTC),
            },
        )

    async def list_top_users_by_requests(self, limit: int = 10) -> list[User]:
        rows = await self.client.run_query(
            self.collection,
            order_by="total_requests_lifetime",
            descending=True,
            limit=limit,
        )
        return [User.from_dict(row) for row in rows]

    async def list_top_users_by_daily_requests(self, limit: int = 10) -> list[User]:
        rows = await self.client.run_query(
            self.collection,
            order_by="request_count",
            descending=True,
            limit=limit,
        )
        return [User.from_dict(row) for row in rows]
