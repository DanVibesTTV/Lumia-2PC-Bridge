# Setting up the 2-PC Bridge

1. Copy the **Pairing Key** shown here.
2. On your **gaming PC**, download **[LumiaBridge.exe](https://github.com/DanVibesTTV/Lumia-2PC-Bridge/releases/latest/download/LumiaBridge.exe)** (latest version, also on the [releases page](https://github.com/DanVibesTTV/Lumia-2PC-Bridge/releases/latest)) and run it. Its setup page opens in your browser and a tray icon appears. If Windows SmartScreen warns you, click **More info → Run anyway**.
3. Click **Find streaming PC**, pick this PC, paste the pairing key and click **Save & connect**.
4. Allow Lumia Stream through Windows Firewall on this PC for **private networks** (TCP 39260, UDP 39251) if Windows asks.
5. Games that also use another Lumia plugin's port (e.g. 39250 for Stream Board Games) need that port under **Extra Ports Games May Reach** here and under **Extra ports to forward** in the bridge app. 39250 is already listed.
6. In each game, use the Lumia API token from *this* PC (Settings → Developer API).

Games on the gaming PC now reach this Lumia Stream as if it were running locally.

**Security:** keep the bridge on your home network only. Anyone who has both the pairing key and your API token can trigger alerts. Use *Allowed Gaming PCs* to lock it to your gaming PC's IP.
