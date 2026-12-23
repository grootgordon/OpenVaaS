"""Server-side OpenVaaS clients for VOD, MPS, identity and administration.

    from openvaas import VodClient

    client = VodClient()  # reads OPENVAAS_* from the environment
    video = client.get_video_info(video_id=video_id)["Video"]
"""

from .core import ApiError, Client, verify_callback
from .mps import MpsClient
from .upload import upload_file
from .vod import VodClient
from .identity import IdentityClient
from .admin import AdminClient

__all__ = ["ApiError", "Client", "MpsClient", "VodClient", "IdentityClient", "AdminClient", "verify_callback", "upload_file"]
