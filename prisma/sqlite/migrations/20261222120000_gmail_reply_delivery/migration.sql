CREATE TABLE "GmailReplyDelivery" (
    "incomingHash" TEXT NOT NULL,
    "bodyHash" TEXT NOT NULL,
    "reservedAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "sentId" TEXT,
    PRIMARY KEY ("incomingHash", "bodyHash")
);
