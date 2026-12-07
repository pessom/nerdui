-- SPDX-FileCopyrightText: 2026 The nerdui Authors
-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertImageScan :one
INSERT INTO image_scans (namespace, image, digest, scanned_at, status, error, scanner,
                         critical, high, medium, low, unknown, fixable, findings, user)
VALUES (@namespace, @image, @digest, @scanned_at, @status, @error, @scanner,
        @critical, @high, @medium, @low, @unknown, @fixable, @findings, @user)
RETURNING id;

-- name: GetImageScan :one
SELECT * FROM image_scans WHERE id = ? AND namespace = ?;

-- name: ListImageScans :many
SELECT id, namespace, image, digest, scanned_at, status, error, scanner,
       critical, high, medium, low, unknown, fixable, user
FROM image_scans
WHERE namespace = @namespace AND (CAST(@image AS TEXT) = '' OR image = CAST(@image AS TEXT))
ORDER BY scanned_at DESC, id DESC
LIMIT 500;

-- name: PruneImageScans :exec
-- Keeps the newest @keep scans of an image.
DELETE FROM image_scans
WHERE id IN (
    SELECT s.id FROM image_scans AS s
    WHERE s.namespace = @namespace AND s.image = @image
    ORDER BY s.scanned_at DESC, s.id DESC
    LIMIT -1 OFFSET @keep
);
