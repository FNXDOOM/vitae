ALTER TABLE "GmailReplyDelivery" ADD COLUMN "mobileReceipt" TEXT;
CREATE UNIQUE INDEX "GmailReplyDelivery_mobileReceipt_key" ON "GmailReplyDelivery"("mobileReceipt");
