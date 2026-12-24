import { readFileSync } from "node:fs";

import type { PrismaClient } from "@/generated/prisma/client";

export async function installAttempts(db: PrismaClient) {
  const ddl = readFileSync("backend/internal/store/002_mobile_regeneration_attempts.sql", "utf8");
  for (const statement of ddl.split(";")) {
    if (statement.trim()) await db.$executeRawUnsafe(statement);
  }
}
