"""Bound DACVAE encoder activations while retaining the complete reference."""

import math
from typing import Any


def encode_reference(codec: Any, waveform: Any, sample_rate: int):
    import torch
    import torchaudio

    window_seconds = 30
    if waveform.shape[-1] <= window_seconds * sample_rate:
        return codec.encode_waveform(
            waveform, sample_rate=sample_rate, normalize_db=-16.0, ensure_max=True
        )

    # Match upstream preprocessing once for the entire clip. Normalizing or
    # resampling independent windows would change loudness and boundary samples.
    waveform = waveform.mean(dim=1, keepdim=True)
    if sample_rate != codec.sample_rate:
        waveform = torchaudio.functional.resample(
            waveform, sample_rate, codec.sample_rate
        )
    waveform = codec._normalize_loudness(
        waveform.squeeze(), sample_rate=codec.sample_rate, target_db=-16.0
    ).reshape(1, 1, -1)

    # The pinned DACVAE encoder consists of local convolutions, pointwise
    # activations and residual additions. Summing convolution receptive fields
    # bounds every residual path. Align windows and their context to latent hops.
    receptive_field = 1
    stride = 1
    for layer in codec.model.encoder.modules():
        if isinstance(layer, torch.nn.Conv1d):
            receptive_field += (layer.kernel_size[0] - 1) * layer.dilation[0] * stride
            stride *= layer.stride[0]
    hop = int(codec.model.hop_length)
    if stride != hop:
        raise ValueError("Reference encoder stride does not match codec hop.")
    context = math.ceil(receptive_field / hop) * hop
    window = max(hop, (window_seconds * codec.sample_rate // hop) * hop)
    length = waveform.shape[-1]
    latents = []
    for start in range(0, length, window):
        end = min(start + window, length)
        left = max(0, start - context)
        right = min(length, end + context)
        latent = codec.encode_waveform(
            waveform[..., left:right],
            sample_rate=codec.sample_rate,
            normalize_db=None,
            ensure_max=False,
        ).cpu()
        offset = (start - left) // hop
        frames = math.ceil((end - start) / hop)
        latents.append(latent[:, offset : offset + frames])
    return torch.cat(latents, dim=1)
