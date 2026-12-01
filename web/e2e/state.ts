import { join } from "node:path"

// Where the auth spec saves the signed-in browser state, for the specs after
// it to start from.
export const userState = join(__dirname, ".tmp", "user.json")
