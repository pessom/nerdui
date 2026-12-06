// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Alert, Text } from "@mantine/core";
import { api, unwrap } from "../../api/client";
import { FileBrowser } from "../files/FileBrowser";
import { containerFilesUrl, uploadContainerFiles } from "./files";

/**
 * The files inside a running container, with its volumes (#21, ADR-0064): browse, preview,
 * download and upload. Needs the terminal's permission and is off with --disable-exec.
 */
export function FilesPanel({
  env,
  namespace,
  id,
  running,
  enabled,
}: {
  env: string;
  namespace: string;
  id: string;
  running: boolean;
  enabled: boolean;
}) {
  if (!enabled)
    return (
      <Alert color="gray">
        Access inside containers is disabled on this server (--disable-exec).
      </Alert>
    );
  if (!running) return <Alert color="gray">Start the container to browse its files.</Alert>;
  return (
    <FileBrowser
      queryKey={["env", env, "containers", namespace, id]}
      rootLabel="/"
      tableLabel="Container files"
      downloadAllLabel="Download all"
      note={
        <Text size="xs" c="dimmed">
          Files of the running container, its volumes included. Uploads are written as root with
          mode 0644 and replace files of the same name.
        </Text>
      }
      list={(dir) =>
        unwrap(
          api.GET("/api/v1/environments/{env}/containers/{id}/files", {
            params: { path: { env, id }, query: { namespace, path: dir } },
          }),
        )
      }
      preview={(file) =>
        unwrap(
          api.GET("/api/v1/environments/{env}/containers/{id}/files/preview", {
            params: { path: { env, id }, query: { namespace, path: file } },
          }),
        )
      }
      downloadUrl={(path) => containerFilesUrl(env, id, "download", { namespace, path })}
      upload={(dir, files) => uploadContainerFiles(env, namespace, id, dir, files)}
    />
  );
}
