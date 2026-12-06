const grid = document.getElementById("mediaGrid");
const searchInput = document.getElementById("searchInput");
const buttons = document.querySelectorAll(".category-button");
const addButton = document.getElementById("addButton");

const discover = document.getElementById("discover");
const discoverSearch = document.getElementById("discoverSearch");
const discoverContent = document.getElementById("discoverContent");
const closeDiscoverBtn = document.getElementById("closeDiscover");

const rateModal = document.getElementById("rateModal");
const rateForm = document.getElementById("rateForm");
const rateCover = document.getElementById("rateCover");
const rateTitle = document.getElementById("rateTitle");
const rateType = document.getElementById("rateType");
const rateStars = document.getElementById("rateStars");
const ratePreviewStars = document.getElementById("ratePreviewStars");
const rateValue = document.getElementById("rateValue");
const rateError = document.getElementById("rateError");
const saveRate = document.getElementById("saveRate");
const cancelRate = document.getElementById("cancelRate");

const SECTION_ORDER = ["Anime", "Movies", "Series", "Games"];

let items = [];
let activeType = "All";

async function loadItems() {
  const res = await fetch("/api/items");
  items = await res.json();
  render();
}

function createCard(item) {
  const card = document.createElement("article");
  card.className = "media-card media-item";

  if (item.cover) {
    const img = document.createElement("img");
    img.className = "cover";
    img.src = item.cover;
    img.alt = item.title;
    card.appendChild(img);
  }

  const info = document.createElement("div");
  info.className = "info";

  const title = document.createElement("h2");
  title.className = "title";
  title.textContent = item.title;

  const stars = document.createElement("span");
  stars.className = "stars";
  stars.style.setProperty("--rating", item.rating);

  info.append(title, stars);

  const del = document.createElement("button");
  del.className = "delete-btn";
  del.textContent = "×";
  del.title = "Delete";
  del.addEventListener("click", async () => {
    if (!confirm(`Delete "${item.title}"?`)) return;
    await fetch(`/api/items/${item.id}`, { method: "DELETE" });
    loadItems();
  });

  card.append(info, del);
  return card;
}

function render() {
  grid.querySelectorAll(".media-item").forEach((el) => el.remove());

  const query = searchInput.value.trim().toLowerCase();

  items
    .filter((item) => activeType === "All" || item.type === activeType)
    .filter((item) => item.title.toLowerCase().includes(query))
    .forEach((item) => grid.appendChild(createCard(item)));
}

buttons.forEach((btn) => {
  btn.addEventListener("click", () => {
    buttons.forEach((b) => b.classList.remove("active"));
    btn.classList.add("active");
    activeType = btn.dataset.type;
    render();
  });
});

searchInput.addEventListener("input", render);

let discoverTimer = null;
let discoverRequest = 0;

function showDiscoverMessage(text) {
  const p = document.createElement("p");
  p.className = "discover-message";
  p.textContent = text;
  discoverContent.replaceChildren(p);
}

function openDiscover() {
  discover.hidden = false;
  document.body.style.overflow = "hidden";
  discoverSearch.value = "";
  loadDiscover();
  discoverSearch.focus();
}

function closeDiscover() {
  discover.hidden = true;
  document.body.style.overflow = "";
}

async function loadDiscover() {
  const q = discoverSearch.value.trim();
  const requestId = ++discoverRequest;

  showDiscoverMessage("Loading...");

  try {
    const res = await fetch(
      "/api/discover" + (q.length >= 2 ? `?q=${encodeURIComponent(q)}` : ""),
    );
    if (!res.ok) throw new Error("Request failed");

    const data = await res.json();
    if (requestId !== discoverRequest) return;
    renderDiscover(data, q.length >= 2 ? q : "");
  } catch {
    if (requestId === discoverRequest) {
      showDiscoverMessage("Could not load. Is the server running?");
    }
  }
}

function markAdded(card) {
  card.disabled = true;

  const badge = document.createElement("span");
  badge.className = "added-badge";
  badge.textContent = "Added";
  card.appendChild(badge);
}

function createPickCard(type, item) {
  const card = document.createElement("button");
  card.type = "button";
  card.className = "media-card pick-card";

  const img = document.createElement("img");
  img.className = "cover";
  img.src = item.cover;
  img.alt = item.title;
  img.loading = "lazy";

  const info = document.createElement("div");
  info.className = "info";

  const title = document.createElement("span");
  title.className = "title";
  title.textContent = item.title;
  info.appendChild(title);

  if (item.year) {
    const year = document.createElement("span");
    year.className = "year";
    year.textContent = item.year;
    info.appendChild(year);
  }

  card.append(img, info);

  if (item.added) {
    markAdded(card);
  } else {
    card.addEventListener("click", () => openRate(type, item, card));
  }

  return card;
}

function renderDiscover(data, q) {
  discoverContent.replaceChildren();

  const order =
    activeType !== "All"
      ? [activeType, ...SECTION_ORDER.filter((t) => t !== activeType)]
      : SECTION_ORDER;

  order.forEach((type) => {
    const section = data[type];
    if (!section) return;
    if (q && !section.items.length && !section.error) return;

    const wrap = document.createElement("section");
    wrap.className = "discover-section";

    const heading = document.createElement("h2");
    heading.textContent = type;
    wrap.appendChild(heading);

    if (section.error || !section.items.length) {
      const note = document.createElement("p");
      note.className = "section-note";
      note.textContent = section.error || "Nothing new to show here.";
      wrap.appendChild(note);
    } else {
      const row = document.createElement("div");
      row.className = "pick-row";
      section.items.forEach((item) =>
        row.appendChild(createPickCard(type, item)),
      );
      wrap.appendChild(row);
    }

    discoverContent.appendChild(wrap);
  });

  if (q && !discoverContent.children.length) {
    showDiscoverMessage(`No results for "${q}".`);
  }
}

addButton.addEventListener("click", openDiscover);
closeDiscoverBtn.addEventListener("click", closeDiscover);

discoverSearch.addEventListener("input", () => {
  clearTimeout(discoverTimer);
  discoverTimer = setTimeout(loadDiscover, 400);
});

let pending = null;
let currentRating = 3;

function setRating(value) {
  currentRating = value;
  rateStars.style.setProperty("--rating", value);
  ratePreviewStars.style.setProperty("--rating", value);
  rateValue.textContent = `${value} / 5`;
}

function ratingFromEvent(e) {
  const rect = rateStars.getBoundingClientRect();
  const ratio = (e.clientX - rect.left) / rect.width;
  return Math.min(5, Math.max(0.5, Math.ceil(ratio * 10) / 2));
}

rateStars.addEventListener("mousemove", (e) => {
  rateStars.style.setProperty("--rating", ratingFromEvent(e));
});

rateStars.addEventListener("mouseleave", () => {
  rateStars.style.setProperty("--rating", currentRating);
});

rateStars.addEventListener("click", (e) => setRating(ratingFromEvent(e)));

function openRate(type, item, card) {
  pending = { type, item, card };

  rateCover.src = item.cover;
  rateTitle.textContent = item.title;
  rateType.textContent = item.year ? `${type} · ${item.year}` : type;
  rateError.hidden = true;
  setRating(3);

  rateModal.hidden = false;
}

function closeRate() {
  rateModal.hidden = true;
  pending = null;
}

cancelRate.addEventListener("click", closeRate);

rateModal.addEventListener("click", (e) => {
  if (e.target === rateModal) closeRate();
});

rateForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!pending) return;

  saveRate.disabled = true;
  saveRate.textContent = "Saving...";
  rateError.hidden = true;

  try {
    const res = await fetch("/api/items", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        title: pending.item.title,
        type: pending.type,
        rating: currentRating,
        coverUrl: pending.item.cover,
        source: pending.item.source,
        externalId: pending.item.externalId,
      }),
    });

    if (res.status === 409) throw new Error("Already in your list.");
    if (!res.ok) throw new Error("Could not save. Try again.");

    const { card } = pending;
    if (discoverSearch.value.trim().length >= 2) markAdded(card);
    else card.remove();

    closeRate();
    loadItems();
  } catch (err) {
    rateError.textContent = err.message;
    rateError.hidden = false;
  } finally {
    saveRate.disabled = false;
    saveRate.textContent = "Add to list";
  }
});

document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!rateModal.hidden) closeRate();
  else if (!discover.hidden) closeDiscover();
});

loadItems();
