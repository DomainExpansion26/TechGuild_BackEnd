"""Settings validation tests (thresholds, pool and concurrency bounds)."""

from __future__ import annotations

import dataclasses

import pytest

from app import worker


def _replace(**overrides):
    return dataclasses.replace(worker.settings, **overrides)


def test_doc_in_selfie_approve_must_exceed_manual():
    with pytest.raises(ValueError, match="DOC_IN_SELFIE_APPROVE_THRESHOLD"):
        _replace(
            doc_in_selfie_approve_threshold=25,
            doc_in_selfie_manual_threshold=25,
        ).validate()


def test_doc_in_selfie_min_confidence_must_be_unit_interval():
    with pytest.raises(ValueError, match="DOC_IN_SELFIE_MIN_CONFIDENCE"):
        _replace(doc_in_selfie_min_confidence=1.5).validate()


def test_qr_concurrent_decodes_must_be_positive():
    with pytest.raises(ValueError, match="QR_MAX_CONCURRENT_DECODES"):
        _replace(qr_max_concurrent_decodes=0).validate()


def test_db_pool_max_connections_must_be_positive():
    with pytest.raises(ValueError, match="DB_POOL_MAX_CONNECTIONS"):
        _replace(db_pool_max_connections=0).validate()


def test_max_delivery_attempts_must_be_positive():
    with pytest.raises(ValueError, match="KYC_MAX_DELIVERY_ATTEMPTS"):
        _replace(kyc_max_delivery_attempts=0).validate()


def test_dead_letter_stream_must_not_be_empty():
    with pytest.raises(ValueError, match="KYC_DEAD_LETTER_STREAM"):
        _replace(kyc_dead_letter_stream="  ").validate()
