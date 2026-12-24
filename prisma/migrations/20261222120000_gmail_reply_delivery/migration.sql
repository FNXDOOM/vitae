CREATE TABLE "GmailReplyDelivery" (
    "incomingHash" TEXT NOT NULL,
    "bodyHash" TEXT NOT NULL,
    "reservedAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "sentId" TEXT,
    CONSTRAINT "GmailReplyDelivery_pkey" PRIMARY KEY ("incomingHash", "bodyHash")
);
