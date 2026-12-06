// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Modal, Text } from "@mantine/core";
import { api, unwrap } from "../../api/client";
import { FileBrowser } from "../files/FileBrowser";
import { volumeDownloadUrl } from "./files";

/** Read-only browser of a volume's files with previews and downloads (#58, ADR-0045). */
export function VolumeBrowser({
  env,
  namespace,
  volume,
  onClose,
}: {
  env: string;
  namespace: string;
  volume?: string;
  onClose: () => void;
}) {
  return (
    <Modal opened={!!volume} onClose={onClose} size="xl" title={volume && `Files of ${volume}`}>
      {volume && (
        <FileBrowser
          queryKey={["env", env, "volumes", namespace, volume]}
          rootLabel={volume}
          tableLabel="Volume files"
          downloadAllLabel="Download volume"
          note={
            <Text size="xs" c="dimmed">
              Read-only. Files are read while containers may write them: stop a database&apos;s
              container for a consistent copy.
            </Text>
          }
          list={(dir) =>
            unwrap(
              api.GET("/api/v1/environments/{env}/volumes/{name}/files", {
                params: { path: { env, name: volume }, query: { namespace, path: dir } },
              }),
            )
          }
          preview={(file) =>
            unwrap(
              api.GET("/api/v1/environments/{env}/volumes/{name}/files/preview", {
                params: { path: { env, name: volume }, query: { namespace, path: file } },
              }),
            )
          }
          downloadUrl={(path) => volumeDownloadUrl(env, namespace, volume, path)}
        />
      )}
    </Modal>
  );
}
