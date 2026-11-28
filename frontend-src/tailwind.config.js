/** @type {import('tailwindcss').Config} */
module.exports = {
  content: ["../frontend/**/*.html", "../frontend/**/*.js"],
  theme: {
    extend: {},
  },
  plugins: [require("daisyui")],
  daisyui: {
    themes: ["dark", "dim"],
  },
};
