"""Reviewed model revisions. Updates require a fresh inference smoke test."""

UPSTREAM_REVISION = "89f9d8fbd4d51ea019867ee1197725ede1df13c5"
MODELS = {
    "small": {
        "repo": "Aratako/Irodori-TTS-v4.1-Small",
        "revision": "2b28324dc263ed5e6638b3cf3dd94c82ead07b4b",
        "file": "model.safetensors",
    },
    "small-mf": {
        "repo": "Aratako/Irodori-TTS-v4.1-Small-MF",
        "revision": "ccc78f5d480b6e51b69b2d5042a14c4da04fea6e",
        "file": "model.safetensors",
    },
    "codec": {
        "repo": "Aratako/Semantic-DACVAE-Japanese-32dim",
        "revision": "47376ee24834d7a05a48ebabfe3cde29b3c5e214",
        "file": "weights.pth",
    },
    "watermark": {
        "repo": "sony/silentcipher",
        "revision": "a1c4d021905e0dc5b24be5f68db5fc4dba410ee1",
        "file": "44_1_khz/73999_iteration/hparams.yaml",
    },
}
