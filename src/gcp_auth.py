from __future__ import annotations

import asyncio
import logging
import os
import time
from collections.abc import Callable

import aiohttp

logger = logging.getLogger(__name__)

_METADATA_TOKEN_URL = (
    "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token"
)
_CLOUD_PLATFORM_SCOPE = "https://www.googleapis.com/auth/cloud-platform"


class GCPTokenProvider:
    """Fetches and caches Google Cloud OAuth2 bearer tokens.

    On Cloud Run, uses the local GCE Metadata Server (~2 ms, zero extra deps).
    Locally, falls back to google-auth ADC / GOOGLE_APPLICATION_CREDENTIALS (dev group)
    or `gcloud auth print-access-token`.
    """

    def __init__(self, get_session: Callable[[], aiohttp.ClientSession]) -> None:
        self._get_session = get_session
        self._token: str | None = None
        self._expires_at: float = 0.0
        self._lock = asyncio.Lock()
        self._metadata_available: bool | None = None

    async def get_token(self) -> str:
        env_token = os.getenv("GCP_ACCESS_TOKEN")
        if env_token:
            return env_token

        now = time.monotonic()
        if self._token and now < self._expires_at:
            return self._token

        async with self._lock:
            now = time.monotonic()
            if self._token and now < self._expires_at:
                return self._token

            if self._metadata_available is not False:
                token_info = await self._fetch_from_metadata()
                if token_info is not None:
                    self._metadata_available = True
                    self._token, expires_in = token_info
                    self._expires_at = time.monotonic() + max(expires_in - 120, 60)
                    return self._token
                self._metadata_available = False

            token, expires_in = await self._fetch_local_token()
            self._token = token
            self._expires_at = time.monotonic() + max(expires_in - 120, 60)
            return self._token

    async def _fetch_from_metadata(self) -> tuple[str, float] | None:
        try:
            session = self._get_session()
            async with session.get(
                _METADATA_TOKEN_URL,
                headers={"Metadata-Flavor": "Google"},
                timeout=aiohttp.ClientTimeout(total=1.5),
            ) as resp:
                if resp.status != 200:
                    return None
                data = await resp.json(content_type=None)
                token = data.get("access_token")
                expires_in = float(data.get("expires_in", 3600))
                if token:
                    return str(token), expires_in
                return None
        except (aiohttp.ClientError, TimeoutError):
            return None

    async def _fetch_local_token(self) -> tuple[str, float]:
        try:
            return await asyncio.to_thread(self._fetch_via_google_auth)
        except ImportError:
            logger.debug("google-auth not installed; falling back to gcloud CLI")
            return await self._fetch_via_gcloud()

    @staticmethod
    def _fetch_via_google_auth() -> tuple[str, float]:
        import google.auth
        import google.auth.transport.requests

        creds, _ = google.auth.default(scopes=[_CLOUD_PLATFORM_SCOPE])
        creds.refresh(google.auth.transport.requests.Request())
        if not creds.token:
            raise RuntimeError(
                "Failed to obtain GCP access token via Application Default Credentials"
            )
        return str(creds.token), 3000.0

    @staticmethod
    async def _fetch_via_gcloud() -> tuple[str, float]:
        proc = await asyncio.create_subprocess_exec(
            "gcloud",
            "auth",
            "print-access-token",
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
        )
        stdout, stderr = await proc.communicate()
        if proc.returncode != 0:
            raise RuntimeError(f"gcloud auth print-access-token failed: {stderr.decode().strip()}")
        token = stdout.decode().strip()
        if not token:
            raise RuntimeError("Empty access token returned by gcloud")
        return token, 3000.0
