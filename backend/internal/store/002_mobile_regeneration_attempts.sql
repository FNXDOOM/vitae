CREATE TABLE IF NOT EXISTS "MobileRegenerationAttempt" (
  "jobId" TEXT PRIMARY KEY NOT NULL,
  "applicationId" TEXT NOT NULL REFERENCES "Application"("id") ON DELETE CASCADE,
  "kind" TEXT NOT NULL,
  "unitId" TEXT NOT NULL,
  "attemptRevision" INTEGER CHECK ("attemptRevision" > 0),
  "phase" TEXT NOT NULL CHECK ("phase" IN (
    'QUEUED','PREPARING','PROVIDER_STARTED','COMMITTED','SUCCEEDED',
    'FAILED_PRE_PROVIDER','QUARANTINED','LEGACY_UNKNOWN'
  )),
  "providerStarted" BOOLEAN,
  "createdAt" TEXT NOT NULL,
  "providerStartedAt" TEXT,
  "finishedAt" TEXT,
  "supersededAt" TEXT,
  CHECK (("phase" = 'LEGACY_UNKNOWN') = ("attemptRevision" IS NULL)),
  CHECK (("phase" = 'LEGACY_UNKNOWN') = ("providerStarted" IS NULL)),
  CHECK (("providerStarted" IS TRUE) = ("providerStartedAt" IS NOT NULL)),
  CHECK ("phase" NOT IN ('QUEUED','PREPARING','FAILED_PRE_PROVIDER') OR "providerStarted" IS FALSE),
  CHECK ("phase" NOT IN ('PROVIDER_STARTED','COMMITTED') OR "providerStarted" IS TRUE),
  CHECK ("supersededAt" IS NULL OR "phase" = 'SUCCEEDED'),
  UNIQUE ("applicationId","kind","unitId","attemptRevision")
);
CREATE UNIQUE INDEX IF NOT EXISTS "MobileRegenerationAttempt_current"
  ON "MobileRegenerationAttempt" ("applicationId","kind","unitId")
  WHERE "supersededAt" IS NULL;
