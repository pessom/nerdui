// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { queryOptions } from "@tanstack/react-query";
import { api, unwrap, type components } from "../../api/client";

export type Procedure = components["schemas"]["Procedure"];
export type ProcedureInput = components["schemas"]["ProcedureInput"];
export type ProcedureStage = components["schemas"]["ProcedureStage"];
export type ProcedureStep = components["schemas"]["ProcedureStep"];
export type StepKind = ProcedureStep["kind"];

export const proceduresKey = ["procedures"] as const;

/** Procedures by name (#83). */
export const proceduresQuery = queryOptions({
  queryKey: proceduresKey,
  queryFn: async () => (await unwrap(api.GET("/api/v1/procedures"))).procedures,
});
