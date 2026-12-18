from __future__ import annotations

from collections.abc import Callable
from datetime import UTC, datetime
from os import getenv
from typing import Any

import aiohttp

from gcp_auth import GCPTokenProvider


class FirestoreAPIError(RuntimeError):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(f"Firestore REST error ({status}): {message}")
        self.status = status
        self.message = message


def encode_value(value: Any) -> dict[str, Any]:
    if value is None:
        return {"nullValue": None}
    if isinstance(value, bool):
        return {"booleanValue": value}
    if isinstance(value, int):
        return {"integerValue": str(value)}
    if isinstance(value, float):
        return {"doubleValue": value}
    if isinstance(value, datetime):
        utc_dt = value.astimezone(UTC) if value.tzinfo is not None else value.replace(tzinfo=UTC)
        return {"timestampValue": utc_dt.isoformat().replace("+00:00", "Z")}
    if isinstance(value, str):
        return {"stringValue": value}
    if isinstance(value, dict):
        return {"mapValue": {"fields": encode_fields(value)}}
    if isinstance(value, list):
        return {"arrayValue": {"values": [encode_value(item) for item in value]}}
    return {"stringValue": str(value)}


def encode_fields(data: dict[str, Any]) -> dict[str, Any]:
    return {key: encode_value(val) for key, val in data.items()}


def decode_value(value: dict[str, Any]) -> Any:
    if "nullValue" in value:
        return None
    if "booleanValue" in value:
        return bool(value["booleanValue"])
    if "integerValue" in value:
        return int(value["integerValue"])
    if "doubleValue" in value:
        return float(value["doubleValue"])
    if "timestampValue" in value:
        return datetime.fromisoformat(str(value["timestampValue"]).replace("Z", "+00:00"))
    if "stringValue" in value:
        return str(value["stringValue"])
    if "mapValue" in value:
        return decode_fields(value["mapValue"].get("fields", {}))
    if "arrayValue" in value:
        return [decode_value(item) for item in value["arrayValue"].get("values", [])]
    return None


def decode_fields(fields: dict[str, Any]) -> dict[str, Any]:
    return {key: decode_value(val) for key, val in fields.items()}


class FirestoreRestClient:
    def __init__(
        self,
        project_id: str,
        database_id: str,
        token_provider: GCPTokenProvider,
        get_session: Callable[[], aiohttp.ClientSession],
    ) -> None:
        self.project_id = project_id
        self.database_id = database_id
        self._token_provider = token_provider
        self._get_session = get_session
        self._doc_prefix = f"projects/{project_id}/databases/{database_id}/documents"
        self._base_url = f"https://firestore.googleapis.com/v1/{self._doc_prefix}"

    async def _headers(self) -> dict[str, str]:
        token = await self._token_provider.get_token()
        return {"Authorization": f"Bearer {token}"}

    async def get_document(self, collection: str, doc_id: str) -> dict[str, Any] | None:
        session = self._get_session()
        url = f"{self._base_url}/{collection}/{doc_id}"
        async with session.get(url, headers=await self._headers()) as resp:
            if resp.status == 404:
                return None
            data = await resp.json(content_type=None)
            if not resp.ok:
                raise FirestoreAPIError(resp.status, str(data))
            return decode_fields(data.get("fields", {}))

    async def set_document(self, collection: str, doc_id: str, data: dict[str, Any]) -> None:
        session = self._get_session()
        url = f"{self._base_url}/{collection}/{doc_id}"
        async with session.patch(
            url,
            headers=await self._headers(),
            json={"fields": encode_fields(data)},
        ) as resp:
            if not resp.ok:
                raise FirestoreAPIError(resp.status, await resp.text())

    async def update_document(self, collection: str, doc_id: str, data: dict[str, Any]) -> None:
        session = self._get_session()
        url = f"{self._base_url}/{collection}/{doc_id}"
        params: list[tuple[str, str]] = [("updateMask.fieldPaths", key) for key in data]
        params.append(("currentDocument.exists", "true"))
        async with session.patch(
            url,
            headers=await self._headers(),
            params=params,
            json={"fields": encode_fields(data)},
        ) as resp:
            if not resp.ok:
                raise FirestoreAPIError(resp.status, await resp.text())

    async def delete_document(self, collection: str, doc_id: str) -> None:
        session = self._get_session()
        url = f"{self._base_url}/{collection}/{doc_id}"
        async with session.delete(url, headers=await self._headers()) as resp:
            if not resp.ok and resp.status != 404:
                raise FirestoreAPIError(resp.status, await resp.text())

    async def commit_increment(
        self,
        collection: str,
        doc_id: str,
        increments: dict[str, int],
        set_fields: dict[str, Any],
    ) -> None:
        session = self._get_session()
        doc_name = f"{self._doc_prefix}/{collection}/{doc_id}"
        write: dict[str, Any] = {
            "update": {
                "name": doc_name,
                "fields": encode_fields(set_fields),
            },
            "updateMask": {"fieldPaths": list(set_fields.keys())},
            "updateTransforms": [
                {"fieldPath": field, "increment": {"integerValue": str(amount)}}
                for field, amount in increments.items()
            ],
            "currentDocument": {"exists": True},
        }
        async with session.post(
            f"{self._base_url}:commit",
            headers=await self._headers(),
            json={"writes": [write]},
        ) as resp:
            if not resp.ok:
                raise FirestoreAPIError(resp.status, await resp.text())

    async def run_query(
        self,
        collection: str,
        *,
        order_by: str | None = None,
        descending: bool = True,
        limit: int = 10,
    ) -> list[dict[str, Any]]:
        session = self._get_session()
        structured_query: dict[str, Any] = {
            "from": [{"collectionId": collection}],
            "limit": limit,
        }
        if order_by:
            structured_query["orderBy"] = [
                {
                    "field": {"fieldPath": order_by},
                    "direction": "DESCENDING" if descending else "ASCENDING",
                }
            ]

        async with session.post(
            f"{self._base_url}:runQuery",
            headers=await self._headers(),
            json={"structuredQuery": structured_query},
        ) as resp:
            data = await resp.json(content_type=None)
            if not resp.ok:
                raise FirestoreAPIError(resp.status, str(data))
            results: list[dict[str, Any]] = []
            for row in data:
                doc = row.get("document")
                if isinstance(doc, dict) and "fields" in doc:
                    results.append(decode_fields(doc["fields"]))
            return results


def create_firestore_client(
    token_provider: GCPTokenProvider,
    get_session: Callable[[], aiohttp.ClientSession],
) -> FirestoreRestClient:
    project_id = getenv("FIRESTORE_PROJECT_ID") or getenv("GOOGLE_CLOUD_PROJECT")
    if not project_id:
        raise ValueError("FIRESTORE_PROJECT_ID environment variable is not set")
    database_id = getenv("FIRESTORE_DATABASE_ID") or "(default)"
    return FirestoreRestClient(
        project_id=project_id,
        database_id=database_id,
        token_provider=token_provider,
        get_session=get_session,
    )
