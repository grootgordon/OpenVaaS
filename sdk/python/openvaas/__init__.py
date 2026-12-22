"""OpenVaaS SDK for Python: a small hand written core (openvaas.core) and a
generated OpenMPS interface layer (openvaas.mps).

    from openvaas import MpsClient

    client = MpsClient()  # reads OPENVAAS_* from the environment
    job = client.submit_media_info_job(input={"Bucket": "media", "Object": "src/movie.mp4"})
    done = client.wait_job(job["Job"]["JobId"])
"""

from .core import ApiError, Client, verify_callback
from .mps import MpsClient
from .vod import VodClient

__all__ = ["ApiError", "Client", "MpsClient", "VodClient", "verify_callback"]
