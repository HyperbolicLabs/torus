// Progressive enhancement for "Compare selected" on the results list: the
// button is enabled for 2 to 4 ticked results, and a fifth can't be ticked.
// Without this script the form still works; /compare takes the first four.
(function () {
  var form = document.getElementById("cmp-form");
  if (!form) return;
  var button = form.querySelector("button");
  var count = form.querySelector("[data-cmp-count]");
  var boxes = document.querySelectorAll('input[form="cmp-form"][name="id"]');
  var max = 4;
  function update() {
    var n = 0;
    boxes.forEach(function (b) { if (b.checked) n++; });
    button.disabled = n < 2;
    boxes.forEach(function (b) { b.disabled = !b.checked && n >= max; });
    count.textContent = n === 0 ? "Tick 2 to 4 results." : n + " selected" + (n >= max ? " (the most)" : n < 2 ? ", tick one more" : "");
  }
  boxes.forEach(function (b) { b.addEventListener("change", update); });
  update();
})();
