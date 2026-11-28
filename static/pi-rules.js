// What is wrong with the Pi at home, decided in one place. The Pi tab colours its chain
// from it and the main page lists its problems from it, so the two never disagree.
// Loaded from <head> by every page, so it is there whichever tab opened first.
//
// piState(d, sp, temp, now)
//   d    — /api/pi (tunnel state, the Pi's last reading, the WireGuard peer)
//   sp   — /api/pi/speed, or null before it has loaded
//   temp — the CPU temperature to judge (the Pi tab passes its live one), or undefined
//   now  — the server's clock, in seconds
// returns { idle, st, broken, issues, devText, senOff }:
//   idle    — null, or [icon, words] while there is nothing to judge yet
//   st      — each link of the chain: '' fine, 'warn', 'bad', 'grey' unknown
//   broken  — the links that are down, so everything after them is unknown
//   issues  — [severity, words], one per problem, only while it applies
//   senOff  — null, or the sensor's /api/pi entry while it has been offline long enough to be a choice
(() => {
  const isHub = (c) => /mosquitto/i.test(c.image || '') || c.name === 'message-hub';
  const isZig = (c) => /zigbee2mqtt/i.test(c.image || '') || c.name === 'zigbee-bridge';
  const stateWord = (s) => s === 'exited' ? 'stopped' : s || 'missing';

  // The internet rating, from fixed thresholds.
  // Great: 50 Mbps down or more and under 30 ms. OK: 10 Mbps or more. Slow: below. Down: the test failed.
  const rating = (t) => !t || !(t.down_mbps > 0) ? 'down' : t.down_mbps >= 50 && (t.ping_ms == null || t.ping_ms < 30) ? 'great' : t.down_mbps >= 10 ? 'ok' : 'slow';
  const lastTest = (sp) => { const all = (sp && sp.tests) || []; return all[all.length - 1]; };
  // The latest attempt failed when its problem is newer than the latest good test and nothing is running.
  const failed = (sp) => !!(sp && sp.problem && !sp.running && (!lastTest(sp) || sp.problemAt > lastTest(sp).time));
  const netRating = (sp) => !sp ? null : failed(sp) ? 'down' : lastTest(sp) ? rating(lastTest(sp)) : null;

  // Each node and the one its news comes through: everything is read over the tunnel, the Pi answers
  // through the home internet, and the sensor is only known through the message hub it reports to.
  const PARENT = { tun: 'vps', net: 'tun', pi: 'net', hub: 'pi', zig: 'hub', dev: 'zig', sen: 'hub' };

  // A sensor offline for half an hour has been unplugged or moved on purpose: an expected absence is not
  // an alarm. It goes grey and off the problem list, as Home Control shows it; a fresh drop-out stays red.
  const SENSOR_CALM = 1800;

  function piState(d, sp, temp, now) {
    const tun = d ? d.tunnel : '';
    const p = d && d.pi, up = tun === 'up';
    const st = { vps: '', tun: '', net: '', pi: '', sen: '', hub: '', zig: '', dev: '' };
    const broken = {}, issues = [];
    let idle = null, devText = '? devices', senOff = null;
    if (!d) idle = ['clock', 'Checking…'];
    else if (tun === 'not-set-up' || tun === 'waiting') idle = ['lock', 'Not connected yet'];
    if (idle) {
      for (const k in st) if (k !== 'vps') st[k] = 'grey';
      return { idle, st, broken, issues, devText, senOff };
    }
    if (tun === 'down') {
      // WireGuard renews its handshake every 2 minutes while traffic flows and drops the keys after
      // 3 without one, so a handshake within 3 minutes means the tunnel holds and the Pi itself is quiet.
      const hs = d.peer && d.peer.handshake;
      if (hs && now - hs < 180) { st.pi = 'bad'; broken.pi = 1; issues.push(['bad', 'Pi not answering']); }
      else { st.tun = 'bad'; broken.tun = 1; issues.push(['bad', 'Tunnel down']); }
    }
    if (p && up) {
      const t = p.throttle || { now: [], past: [] }, c = temp != null ? temp : p.cpu_temp_c;
      if (t.now && t.now.length) issues.push(['bad', t.now.includes('under-voltage') ? 'Pi short of power' : 'Pi running hot']);
      else if (c != null && c >= 80) issues.push(['bad', 'Pi running hot']);
      st.pi = (t.now && t.now.length) || (c != null && c >= 80) ? 'bad' : (c != null && c >= 70) || (t.past && t.past.length) ? 'warn' : '';
      const list = p.containers || [];
      const hub = list.find(isHub), zc = list.find(isZig), z = p.zigbee;
      if (!hub || hub.state !== 'running') {
        st.hub = 'bad'; broken.hub = 1;
        issues.push(['bad', 'Hub ' + (hub ? stateWord(hub.state) : 'missing')]);
      }
      if (zc && zc.state !== 'running') { st.zig = 'bad'; broken.zig = 1; issues.push(['bad', 'Bridge ' + stateWord(zc.state)]); }
      else if (z && z.bridge && z.bridge !== 'online') { st.zig = 'bad'; broken.zig = 1; issues.push(['bad', 'Bridge ' + z.bridge]); }
      if (!broken.zig && z && z.bridge === 'online' && z.devices != null) devText = `${z.devices} device${z.devices === 1 ? '' : 's'}`;
      else st.dev = 'grey';
      // The presence sensor: its last will on the hub says offline the moment it drops off the Wi-Fi.
      const sn = p.sensor;
      if (!sn || !sn.status) st.sen = 'grey';
      else if (sn.status !== 'online') {
        if (sn.offline_since && now - sn.offline_since >= SENSOR_CALM) { st.sen = 'grey'; senOff = sn; }
        else { st.sen = 'bad'; issues.push(['bad', 'Sensor offline']); }
      }
      const r = netRating(sp);
      st.net = r === 'down' ? 'bad' : r === 'slow' ? 'warn' : r ? '' : 'grey';
      if (r === 'down') issues.push(['bad', 'Internet down']);
      const others = list.filter(c => c !== hub && c !== zc && c.state !== 'running');
      if (others.length) issues.push(['warn', others.length === 1 ? `${others[0].name} ${stateWord(others[0].state)}` : `${others.length} containers stopped`]);
      if (!(t.now && t.now.length) && t.past && t.past.length) issues.push(['warn', (t.past.includes('under-voltage') ? 'Low power' : 'Throttled') + ' since boot']);
      if (c != null && c >= 70 && c < 80) issues.push(['warn', 'Pi running warm']);
      if (r === 'slow') issues.push(['warn', 'Slow internet']);
    }
    // Everything after a broken link is unknown, so it goes grey.
    const dead = (k) => { for (let a = PARENT[k]; a; a = PARENT[a]) if (broken[a]) return true; return false; };
    for (const k in st) if (dead(k)) st[k] = 'grey';
    return { idle, st, broken, issues, devText, senOff };
  }

  window.PI_RULES = { piState, isHub, isZig, stateWord, rating, lastTest, failed, netRating, PARENT, SENSOR_CALM };
})();
