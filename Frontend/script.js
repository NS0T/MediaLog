const items = [
  {
    title: "The Last of Us",
    type: "Games",
    cover: "assets/covers/the-last-of-us.jpg",
    rating: 4.5,
  },
  {
    title: "Interstellar",
    type: "Movies",
    cover: "assets/covers/interstellar.jpg",
    rating: 5,
  },
  {
    title: "Neon Genesis Evangelion",
    type: "Anime",
    cover: "assets/covers/neon-genesis-evangelion.jpg",
    rating: 4.5,
  },
  {
    title: "Dirk Gently's Holistic Detective Agency",
    type: "Series",
    cover: "assets/covers/dirk-gently.jpg",
    rating: 4,
  },
];

const grid = document.getElementById("mediaGrid");
const searchInput = document.getElementById("searchInput");
const buttons = document.querySelectorAll(".category-button");

let activeType = "All";

function render() {
  grid.querySelectorAll(".media-item").forEach((el) => el.remove());

  const query = searchInput.value.trim().toLowerCase();

  items
    .filter((item) => activeType === "All" || item.type === activeType)
    .filter((item) => item.title.toLowerCase().includes(query))
    .forEach((item) => {
      const card = document.createElement("article");
      card.className = "media-card media-item";
      card.innerHTML = `
        <img class="cover" src="${item.cover}" alt="${item.title}" />
        <div class="info">
          <h2 class="title">${item.title}</h2>
          <span class="stars" style="--rating:${item.rating}"></span>
        </div>
      `;
      grid.appendChild(card);
    });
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

render();
