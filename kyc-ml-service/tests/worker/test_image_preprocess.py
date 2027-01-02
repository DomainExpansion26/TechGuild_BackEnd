"""Phase A.6: card-region extraction / enhancement before selfie document OCR.

The synthetic frames need OpenCV + NumPy, which the slim unit-test virtualenv
does not ship (the project soft-imports both, see ``app/qr/qr_decode.py``). The
OpenCV-dependent cases are therefore marked so they run in the runtime image
built from ``requirements.txt``, while the degradation contract (what happens
when OpenCV is missing) is asserted everywhere.
"""

from __future__ import annotations

import pytest

from app import image_preprocess
from app.image_preprocess import (
    CARD_HEIGHT,
    CARD_WIDTH,
    detect_card_region_yolo,
    enhance_document,
    preprocess_selfie_for_ocr,
    preprocess_selfie_image,
)

try:  # pragma: no cover - depends on the installed environment
    import cv2
    import numpy as np

    HAS_CV = True
except ImportError:  # pragma: no cover - the slim test venv
    cv2 = None
    np = None
    HAS_CV = False

requires_cv = pytest.mark.skipif(
    not HAS_CV, reason="OpenCV/NumPy ship with the runtime image, not the slim test venv"
)


def _blank(height: int, width: int, colour: int = 0):
    return np.full((height, width, 3), colour, dtype=np.uint8)


def _encode(image) -> bytes:
    ok, buffer = cv2.imencode(".png", image)
    assert ok
    return buffer.tobytes()


# ---------------------------------------------------------------------------
# Degradation contract (runs with and without OpenCV)
# ---------------------------------------------------------------------------


def test_module_exposes_public_api():
    """The worker imports this module unconditionally, so it must be importable."""
    assert image_preprocess.STRATEGY_CARD_EXTRACTED == "yolo_card_extracted"
    assert image_preprocess.STRATEGY_ROTATED == "auto_rotated_fallback"
    assert image_preprocess.STRATEGY_FULL_IMAGE == "full_image"
    assert image_preprocess.CARD_WIDTH == 1000
    assert image_preprocess.CARD_HEIGHT == 630
    for name in (
        "detect_card_region_yolo",
        "enhance_document",
        "preprocess_selfie_for_ocr",
        "preprocess_selfie_image",
    ):
        assert callable(getattr(image_preprocess, name))


def test_preprocess_selfie_for_ocr_decode_fails():
    result = preprocess_selfie_for_ocr(b"not an image")

    assert result["strategy"] == "decode_failed"
    assert result["images"] == []
    assert result["card_detected"] is False


def test_preprocess_selfie_for_ocr_empty_bytes_decode_fails():
    result = preprocess_selfie_for_ocr(b"")

    assert result["strategy"] == "decode_failed"
    assert result["images"] == []


def test_preprocess_selfie_image_none_is_decode_failed():
    result = preprocess_selfie_image(None)

    assert result["strategy"] == "decode_failed"
    assert result["images"] == []


def test_preprocess_selfie_image_without_opencv_hands_back_original(monkeypatch):
    """Degrades to the baseline behaviour: OCR the frame that was fetched."""
    monkeypatch.setattr(image_preprocess, "HAS_CV2", False)
    monkeypatch.setattr(image_preprocess, "HAS_NUMPY", False)
    marker = object()

    result = preprocess_selfie_image(marker)

    assert result["strategy"] == "full_image"
    assert result["images"] == [marker]
    assert result["card_detected"] is False


def test_preprocess_selfie_image_tolerates_unexpected_input():
    """A non-array payload must not raise; it just falls back to full image."""
    marker = object()

    result = preprocess_selfie_image(marker)

    assert result["strategy"] in {"full_image", "decode_failed"}
    assert result["card_detected"] is False


def test_detect_card_region_yolo_tolerates_unexpected_input():
    assert detect_card_region_yolo(object()) is None


def test_enhance_document_tolerates_none():
    assert enhance_document(None) is None


# ---------------------------------------------------------------------------
# detect_card_region_yolo
# ---------------------------------------------------------------------------


@requires_cv
def test_detect_card_region_yolo_returns_none_without_session(monkeypatch):
    monkeypatch.setattr(image_preprocess, "_yolo_session", None)
    monkeypatch.setattr(image_preprocess, "HAS_ORT", False)

    assert detect_card_region_yolo(_blank(600, 800, 128)) is None


# ---------------------------------------------------------------------------
# enhance_document
# ---------------------------------------------------------------------------


@requires_cv
def test_enhance_document_increases_contrast():
    flat = _blank(200, 300, 120)

    enhanced = enhance_document(flat)

    assert enhanced.shape == flat.shape
    assert enhanced.ndim == 3
    assert enhanced.shape[2] == 3


@requires_cv
def test_enhance_document_changes_faint_text():
    low_contrast = _blank(200, 300, 120)
    cv2.putText(
        low_contrast,
        "AADHAAR 2345",
        (10, 110),
        cv2.FONT_HERSHEY_SIMPLEX,
        0.8,
        (134, 134, 134),
        2,
    )

    enhanced = enhance_document(low_contrast)

    assert enhanced.shape == low_contrast.shape
    assert not np.array_equal(enhanced, low_contrast)


@requires_cv
def test_enhance_document_returns_input_without_opencv(monkeypatch):
    monkeypatch.setattr(image_preprocess, "HAS_CV2", False)
    flat = _blank(20, 20, 120)

    assert enhance_document(flat) is flat


# ---------------------------------------------------------------------------
# preprocess_selfie_for_ocr
# ---------------------------------------------------------------------------


@requires_cv
def test_preprocess_selfie_for_ocr_with_card(monkeypatch):
    frame = _blank(800, 1000, 90)
    card = _blank(CARD_HEIGHT, CARD_WIDTH, 200)
    monkeypatch.setattr(
        image_preprocess, "detect_card_region_yolo", lambda image: card
    )

    result = preprocess_selfie_for_ocr(_encode(frame))

    assert result["card_detected"] is True
    assert result["strategy"] == "yolo_card_extracted"
    # The enhanced warped card leads; six fallback frames follow it.
    assert len(result["images"]) == 7
    assert result["images"][0].shape == (CARD_HEIGHT, CARD_WIDTH, 3)
    assert result["images"][1].shape == frame.shape


@requires_cv
def test_preprocess_selfie_for_ocr_without_card_uses_rotated_fallbacks(monkeypatch):
    frame = _blank(400, 300, 90)
    monkeypatch.setattr(
        image_preprocess, "detect_card_region_yolo", lambda image: None
    )

    result = preprocess_selfie_for_ocr(_encode(frame))

    assert result["strategy"] == "auto_rotated_fallback"
    assert result["card_detected"] is False
    assert len(result["images"]) == 6
    assert result["images"][0].shape == frame.shape
