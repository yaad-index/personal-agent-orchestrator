import { client } from "./client";

// The user listener has its own routes. Add typed endpoints here as they land.
export const call = client("/v1");
