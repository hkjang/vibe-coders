import { z } from "zod";

export const editKeySchema = z.object({
  name: z.string(),
  owner: z.string(),
  team: z.string(),
  role: z.string(),
  status: z.enum(["active", "disabled"]),
});
export type EditKeyForm = z.infer<typeof editKeySchema>;
