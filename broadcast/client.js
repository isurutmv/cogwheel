/*
 * CogwheelEcho: a small client for Cogwheel broadcasting (the Pusher protocol).
 *
 *   <script src="/broadcasting/client.js"></script>
 *   const echo = new CogwheelEcho({ key: "app-key" });
 *   echo.channel("news").listen("PostPublished", (post) => { ... });
 *   echo.private("orders.7").listen("OrderShipped", (order) => { ... });
 *   echo.join("chat.1").here((users) => {}).joining((u) => {}).leaving((u) => {});
 *
 * Works in browsers and in Node 22+ (pass host, and fetch headers for auth).
 */
(function (root) {
  "use strict";

  function csrfToken() {
    if (typeof document === "undefined") return "";
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? meta.getAttribute("content") : "";
  }

  function decode(data) {
    if (typeof data !== "string") return data;
    try { return JSON.parse(data); } catch (e) { return data; }
  }

  function Channel(echo, name) {
    this.echo = echo;
    this.name = name;
    this.listeners = {};
    this.onSubscribed = [];
    this.onError = [];
    this.subscribed = false;
  }
  Channel.prototype.listen = function (event, cb) {
    (this.listeners[event] = this.listeners[event] || []).push(cb);
    return this;
  };
  Channel.prototype.stopListening = function (event, cb) {
    var list = this.listeners[event] || [];
    this.listeners[event] = cb ? list.filter(function (f) { return f !== cb; }) : [];
    return this;
  };
  Channel.prototype.whenSubscribed = function (cb) {
    if (this.subscribed) cb();
    this.onSubscribed.push(cb);
    return this;
  };
  Channel.prototype.error = function (cb) { this.onError.push(cb); return this; };
  Channel.prototype.whisper = function (event, data) {
    this.echo._send({ event: "client-" + event, channel: this.name, data: data || {} });
    return this;
  };
  Channel.prototype.listenForWhisper = function (event, cb) { return this.listen("client-" + event, cb); };
  Channel.prototype._emit = function (event, data) {
    (this.listeners[event] || []).forEach(function (cb) { cb(data); });
  };

  function PresenceChannel(echo, name) {
    Channel.call(this, echo, name);
    this.members = {};
    this.onHere = [];
    this.onJoining = [];
    this.onLeaving = [];
  }
  PresenceChannel.prototype = Object.create(Channel.prototype);
  PresenceChannel.prototype.here = function (cb) {
    this.onHere.push(cb);
    if (this.subscribed) cb(this._list());
    return this;
  };
  PresenceChannel.prototype.joining = function (cb) { this.onJoining.push(cb); return this; };
  PresenceChannel.prototype.leaving = function (cb) { this.onLeaving.push(cb); return this; };
  PresenceChannel.prototype._list = function () {
    var m = this.members;
    return Object.keys(m).map(function (id) { return m[id]; });
  };

  function CogwheelEcho(options) {
    options = options || {};
    var loc = typeof location !== "undefined" ? location : null;
    this.options = {
      key: options.key,
      host: options.host || (loc ? loc.host : "localhost:8000"),
      scheme: options.scheme || (loc && loc.protocol === "https:" ? "wss" : "ws"),
      authEndpoint: options.authEndpoint || "/broadcasting/auth",
      authHeaders: options.authHeaders || {},
      authBase: options.authBase || (loc ? "" : "http://" + (options.host || "localhost:8000")),
      csrfToken: options.csrfToken || csrfToken(),
    };
    this.channels = {};
    this.socket_id = null;
    this.activityTimeout = 30000;
    this.retries = 0;
    this.closedByUser = false;
    this.connect();
  }

  CogwheelEcho.prototype.connect = function () {
    var self = this;
    var url = this.options.scheme + "://" + this.options.host + "/app/" + this.options.key + "?protocol=7&client=cogwheel-js&version=1.0";
    var ws = (this.ws = new WebSocket(url));
    ws.onmessage = function (e) { self._receive(JSON.parse(e.data)); };
    ws.onclose = function () {
      self.socket_id = null;
      clearTimeout(self.pingTimer);
      Object.keys(self.channels).forEach(function (n) { self.channels[n].subscribed = false; });
      if (self.closedByUser) return;
      var delay = Math.min(1000 * Math.pow(2, self.retries++), 10000);
      setTimeout(function () { self.connect(); }, delay);
    };
    ws.onerror = function () {};
  };

  CogwheelEcho.prototype._send = function (msg) {
    if (this.ws && this.ws.readyState === 1) this.ws.send(JSON.stringify(msg));
  };

  // Ping when quiet for the activity timeout; give up if no pong comes back.
  CogwheelEcho.prototype._resetPing = function () {
    var self = this;
    clearTimeout(this.pingTimer);
    this.pingTimer = setTimeout(function () {
      self._send({ event: "pusher:ping", data: {} });
      self.pingTimer = setTimeout(function () { self.ws.close(); }, 30000);
    }, this.activityTimeout);
  };

  CogwheelEcho.prototype._receive = function (msg) {
    var self = this;
    this._resetPing();
    var data = decode(msg.data);
    var ch = msg.channel ? this.channels[msg.channel] : null;
    switch (msg.event) {
      case "pusher:connection_established":
        this.socket_id = data.socket_id;
        this.activityTimeout = (data.activity_timeout || 30) * 1000;
        this.retries = 0;
        Object.keys(this.channels).forEach(function (n) { self._subscribe(self.channels[n]); });
        return;
      case "pusher:ping":
        this._send({ event: "pusher:pong", data: {} });
        return;
      case "pusher:pong":
        return;
      case "pusher:error":
        if (typeof console !== "undefined") console.warn("broadcast error", data);
        return;
      case "pusher_internal:subscription_succeeded":
        if (!ch) return;
        ch.subscribed = true;
        if (ch instanceof PresenceChannel && data && data.presence) {
          ch.members = {};
          (data.presence.ids || []).forEach(function (id) {
            ch.members[id] = { id: id, info: data.presence.hash[id] };
          });
          ch.onHere.forEach(function (cb) { cb(ch._list()); });
        }
        ch.onSubscribed.forEach(function (cb) { cb(); });
        return;
      case "pusher:subscription_error":
        if (ch) ch.onError.forEach(function (cb) { cb(data); });
        return;
      case "pusher_internal:member_added":
        if (ch instanceof PresenceChannel) {
          var m = { id: data.user_id, info: data.user_info };
          ch.members[m.id] = m;
          ch.onJoining.forEach(function (cb) { cb(m); });
        }
        return;
      case "pusher_internal:member_removed":
        if (ch instanceof PresenceChannel) {
          var gone = ch.members[data.user_id] || { id: data.user_id };
          delete ch.members[data.user_id];
          ch.onLeaving.forEach(function (cb) { cb(gone); });
        }
        return;
    }
    if (ch) ch._emit(msg.event, data);
  };

  CogwheelEcho.prototype._subscribe = function (ch) {
    var self = this;
    if (!this.socket_id) return; // subscribed on connect
    if (ch.name.indexOf("private-") !== 0 && ch.name.indexOf("presence-") !== 0) {
      this._send({ event: "pusher:subscribe", data: { channel: ch.name } });
      return;
    }
    var headers = { "Content-Type": "application/json", Accept: "application/json", "X-Socket-ID": this.socket_id };
    if (this.options.csrfToken) headers["X-CSRF-TOKEN"] = this.options.csrfToken;
    Object.keys(this.options.authHeaders).forEach(function (k) { headers[k] = self.options.authHeaders[k]; });
    fetch(this.options.authBase + this.options.authEndpoint, {
      method: "POST",
      credentials: "same-origin",
      headers: headers,
      body: JSON.stringify({ socket_id: this.socket_id, channel_name: ch.name }),
    })
      .then(function (r) {
        if (!r.ok) throw { status: r.status, error: "authorization failed" };
        return r.json();
      })
      .then(function (a) {
        self._send({ event: "pusher:subscribe", data: { channel: ch.name, auth: a.auth, channel_data: a.channel_data } });
      })
      .catch(function (err) { ch.onError.forEach(function (cb) { cb(err); }); });
  };

  CogwheelEcho.prototype._channel = function (name, Kind) {
    if (!this.channels[name]) {
      this.channels[name] = new Kind(this, name);
      this._subscribe(this.channels[name]);
    }
    return this.channels[name];
  };

  CogwheelEcho.prototype.channel = function (name) { return this._channel(name, Channel); };
  CogwheelEcho.prototype.private = function (name) { return this._channel("private-" + name, Channel); };
  CogwheelEcho.prototype.join = function (name) { return this._channel("presence-" + name, PresenceChannel); };

  CogwheelEcho.prototype.leave = function (name) {
    var self = this;
    [name, "private-" + name, "presence-" + name].forEach(function (n) {
      if (self.channels[n]) {
        self._send({ event: "pusher:unsubscribe", data: { channel: n } });
        delete self.channels[n];
      }
    });
  };

  // socketId is sent as X-Socket-ID so the server can leave this tab out of
  // broadcasts it triggers (broadcast.Except).
  CogwheelEcho.prototype.socketId = function () { return this.socket_id; };

  CogwheelEcho.prototype.disconnect = function () {
    this.closedByUser = true;
    clearTimeout(this.pingTimer);
    if (this.ws) this.ws.close();
  };

  root.CogwheelEcho = CogwheelEcho;
  if (typeof module !== "undefined" && module.exports) module.exports = CogwheelEcho;
})(typeof window !== "undefined" ? window : globalThis);
