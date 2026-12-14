# Setting up the 2-PC Bridge

1. Copy the **Pairing Key** shown here.
2. On your gaming PC, start **Lumia 2-PC Bridge** (`LumiaBridge.exe`). Its setup page opens in your browser.
3. Click **Find streaming PC**, pick this PC, paste the pairing key and click **Save & connect**.
4. Allow Lumia Stream through Windows Firewall on this PC for **private networks** (TCP 39250, UDP 39251) if Windows asks.
5. In each game, use the Lumia API token from *this* PC (Settings → Developer API).

Games on the gaming PC now reach this Lumia Stream as if it were running locally.

**Security:** keep the bridge on your home network only. Anyone who has both the pairing key and your API token can trigger alerts. Use *Allowed Gaming PCs* to lock it to your gaming PC's IP.
