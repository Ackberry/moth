(function () {
  var report = document.getElementById("report-form");
  if (report) setupReport(report);

  function setupReport(form) {
    var lat = form.elements.lat;
    var lon = form.elements.lon;
    var tag = form.elements.pole_tag;
    var status = document.getElementById("geo-status");
    var use = document.getElementById("use-location");
    var samples = document.getElementById("report-samples");
    var submit = document.getElementById("submit-report");
    var submitLabel = document.getElementById("submit-label");
    var idleLabel = submitLabel.textContent;
    var locationRequest = 0;

    function clearLocationRequest() {
      locationRequest++;
      use.disabled = false;
      status.textContent = "";
    }

    if (navigator.geolocation) {
      use.hidden = false;
      use.addEventListener("click", function () {
        var request = ++locationRequest;
        use.disabled = true;
        status.textContent = "Asking the browser for your location…";
        navigator.geolocation.getCurrentPosition(function (pos) {
          if (request !== locationRequest) return;
          use.disabled = false;
          lat.value = pos.coords.latitude.toFixed(6);
          lon.value = pos.coords.longitude.toFixed(6);
          status.textContent = "Location filled in. You can edit the coordinates.";
        }, function () {
          if (request !== locationRequest) return;
          use.disabled = false;
          status.textContent = "Could not get your location. Enter coordinates or use a GPS-tagged JPEG.";
        }, { enableHighAccuracy: true, timeout: 12000 });
      });
    }

    lat.addEventListener("input", clearLocationRequest);
    lon.addEventListener("input", clearLocationRequest);

    samples.querySelectorAll("[data-lat]").forEach(function (button) {
      button.addEventListener("click", function () {
        // A delayed geolocation result must not overwrite a sample or a manual edit.
        clearLocationRequest();
        lat.value = button.dataset.lat;
        lon.value = button.dataset.lon;
        tag.value = button.dataset.tag || "";
        status.textContent = "Sample coordinates filled in.";
      });
    });
    samples.hidden = false;

    form.addEventListener("submit", function (event) {
      if (submit.disabled) {
        event.preventDefault();
        return;
      }
      submit.disabled = true;
      // A location answer that arrives after submit must not overwrite the checking status.
      locationRequest++;
      use.disabled = true;
      form.setAttribute("aria-busy", "true");
      submitLabel.textContent = "Checking inventories…";
      status.textContent = "Checking the streetlight and road inventories. This can take a few seconds.";
    });

    window.addEventListener("pageshow", function () {
      clearLocationRequest();
      submit.disabled = false;
      form.removeAttribute("aria-busy");
      submitLabel.textContent = idleLabel;
    });
  }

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
})();
