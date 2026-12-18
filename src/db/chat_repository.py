from datetime import UTC, datetime
from os import getenv

from db.client import FirestoreRestClient
from db.models import Chat


class ChatRepository:
    def __init__(self, client: FirestoreRestClient):
        self.client = client
        collection_name = getenv("CHATS_COLLECTION")
        if not collection_name:
            raise ValueError("CHATS_COLLECTION environment variable is not set")
        self.collection = collection_name

    async def get_chat(self, chat_id: int) -> Chat | None:
        data = await self.client.get_document(self.collection, str(chat_id))
        return Chat.from_dict(data) if data is not None else None

    async def create_chat(self, chat: Chat) -> None:
        await self.client.set_document(self.collection, str(chat.chat_id), chat.to_dict())

    async def update_chat(self, chat_id: int, chat: Chat) -> None:
        await self.client.update_document(self.collection, str(chat_id), chat.to_dict())

    async def delete_chat(self, chat_id: int) -> None:
        await self.client.delete_document(self.collection, str(chat_id))

    async def list_chats(self, limit: int = 10) -> list[Chat]:
        rows = await self.client.run_query(self.collection, limit=limit)
        return [Chat.from_dict(row) for row in rows]

    async def increment_message_count(self, chat_id: int, increment: int = 1) -> None:
        await self.client.commit_increment(
            self.collection,
            str(chat_id),
            increments={"message_count": increment},
            set_fields={"updated_at": datetime.now(UTC)},
        )

    async def reset_message_count(self, chat_id: int) -> None:
        await self.client.update_document(
            self.collection,
            str(chat_id),
            {"message_count": 0, "updated_at": datetime.now(UTC)},
        )

    async def list_top_chats_by_messages(self, limit: int = 10) -> list[Chat]:
        rows = await self.client.run_query(
            self.collection,
            order_by="message_count",
            descending=True,
            limit=limit,
        )
        return [Chat.from_dict(row) for row in rows]
