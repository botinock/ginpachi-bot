from datetime import UTC, datetime
from os import getenv

from google.cloud.firestore import AsyncClient, Increment, Query

from db.models import Chat


class ChatRepository:
    def __init__(self, client: AsyncClient):
        self.client = client
        collection_name = getenv("CHATS_COLLECTION")
        if not collection_name:
            raise ValueError("CHATS_COLLECTION environment variable is not set")
        self.collection = self.client.collection(collection_name)

    async def get_chat(self, chat_id: int) -> Chat | None:
        doc = await self.collection.document(str(chat_id)).get()
        if doc.exists:
            return Chat.model_validate(doc.to_dict())
        return None

    async def create_chat(self, chat: Chat) -> None:
        await self.collection.document(str(chat.chat_id)).set(chat.model_dump())

    async def update_chat(self, chat_id: int, chat: Chat) -> None:
        await self.collection.document(str(chat_id)).update(chat.model_dump())

    async def delete_chat(self, chat_id: int) -> None:
        await self.collection.document(str(chat_id)).delete()

    async def list_chats(self, limit: int = 10) -> list[Chat]:
        query = self.collection.limit(limit)
        chats: list[Chat] = []
        async for doc in query.stream():
            chats.append(Chat.model_validate(doc.to_dict()))
        return chats

    async def increment_message_count(self, chat_id: int, increment: int = 1) -> None:
        chat_ref = self.collection.document(str(chat_id))
        await chat_ref.update(
            {
                "message_count": Increment(increment),
                "updated_at": datetime.now(UTC),
            }
        )

    async def reset_message_count(self, chat_id: int) -> None:
        chat_ref = self.collection.document(str(chat_id))
        await chat_ref.update(
            {
                "message_count": 0,
                "updated_at": datetime.now(UTC),
            }
        )

    async def list_top_chats_by_messages(self, limit: int = 10) -> list[Chat]:
        query = self.collection.order_by("message_count", direction=Query.DESCENDING).limit(limit)
        chats: list[Chat] = []
        async for doc in query.stream():
            chats.append(Chat.model_validate(doc.to_dict()))
        return chats
