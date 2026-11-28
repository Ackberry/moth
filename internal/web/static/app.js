(function () {
  var lat = document.getElementById("lat");
  var lon = document.getElementById("lon");
  var tag = document.getElementById("pole-tag");
  var status = document.getElementById("geo-status");
  var use = document.getElementById("use-location");

  function setStatus(text) {
    if (status) status.textContent = text;
  }

  if (use && navigator.geolocation) {
    use.addEventListener("click", function () {
      setStatus("Asking the browser for this location…");
      navigator.geolocation.getCurrentPosition(function (pos) {
        lat.value = pos.coords.latitude.toFixed(6);
        lon.value = pos.coords.longitude.toFixed(6);
        setStatus("Location filled in. You can edit it.");
      }, function () {
        setStatus("Location was blocked. Type the latitude and longitude.");
      }, { enableHighAccuracy: true, timeout: 12000 });
    });
  } else if (use) {
    use.hidden = true;
    setStatus("This browser has no location API. Type the coordinates.");
  }

  document.querySelectorAll("[data-lat]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      if (lat) lat.value = btn.getAttribute("data-lat");
      if (lon) lon.value = btn.getAttribute("data-lon");
      if (tag) tag.value = btn.getAttribute("data-tag") || "";
      setStatus("Sample coordinates filled in. Add a photo, then find the owner.");
    });
  });

  document.querySelectorAll("[data-copy]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var el = document.querySelector(btn.getAttribute("data-copy"));
      if (!el) return;
      var text = el.value || el.textContent || "";
      var done = function () {
        var previous = btn.textContent;
        btn.textContent = "Copied";
        setTimeout(function () { btn.textContent = previous; }, 1500);
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done, function () {
          el.focus();
          el.select();
        });
      } else {
        el.focus();
        el.select();
        done();
      }
    });
  });

  var form = document.querySelector('form[action="/cases"]');
  if (form) {
    form.addEventListener("submit", function () {
      var button = document.getElementById("submit-report");
      if (button) {
        button.disabled = true;
        button.textContent = "Checking inventories…";
      }
    });
  }
})();
