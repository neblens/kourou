import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";
import mermaid from "astro-mermaid";

// The API reference has one page per action, grouped by resource.
const apiGroups = [
	["Models", "models"],
	["Versions", "versions"],
	["Builds", "builds"],
	["Tags", "tags"],
	["Formats", "formats"],
	["Storage", "storage"],
	["Subscriptions", "subscriptions"],
	["Notifications", "notifications"],
];

// The client reference has one page per kouadm command, grouped in the order an operator reaches for them.
const clientGroups = [
	["Profiles", "profiles"],
	["Organizations", "organizations"],
	["Service accounts", "service-accounts"],
	["Limits", "limits"],
	["Storage locations", "locations"],
	["Operators", "operators"],
	["Certificates", "certs"],
	["Compose", "compose"],
	["Install", "install"],
];

// The operator guides follow a Compose install, then a Kubernetes one, then a custom one, then the organizations it serves, then its day-to-day running.
const operateGuideGroups = [
	["Deploy with Docker Compose", "install"],
	["Deploy on Kubernetes", "kubernetes"],
	["Custom deployment", "custom-deployment"],
	["Organizations", "organizations"],
	["Limits", "limits"],
	["Storage locations", "storage-locations"],
	[
		"Operations",
		"operations",
		[
			["Operators", "operators"],
			["Install", "install"],
		],
	],
];

export default defineConfig({
	site: "https://kourou.neblens.com",
	// Listen on every address, like the Go services, so the dev container can forward the port.
	server: { port: 3103, host: true },
	// Keep small fonts as files: inlined, every page would carry glyph ranges it never uses.
	vite: {
		build: {
			assetsInlineLimit: (file) =>
				file.endsWith(".woff2") ? false : undefined,
		},
	},
	integrations: [
		mermaid({
			theme: "base",
			autoTheme: false,
			enableLog: false,
			mermaidConfig: {
				themeVariables: {
					background: "transparent",
					fontFamily: "'Inter Variable', sans-serif",
					primaryColor: "#f3f6ff",
					primaryBorderColor: "#0c2340",
					primaryTextColor: "#0c2340",
					secondaryColor: "#e4ebfe",
					tertiaryColor: "#f9fbff",
					textColor: "#0c2340",
					lineColor: "#485cc7",
					arrowheadColor: "#485cc7",
					signalColor: "#485cc7",
					clusterBkg: "#f9fbff",
					clusterBorder: "#a0b9ef",
					edgeLabelBackground: "#f9fbff",
					noteBkgColor: "#fee8c7",
					noteBorderColor: "#ca950e",
					noteTextColor: "#0c2340",
				},
			},
		}),
		starlight({
			title: "Kourou",
			logo: {
				light: "./src/assets/kourou-logo-color.svg",
				dark: "./src/assets/kourou-logo-negative.svg",
				alt: "Kourou",
				replacesTitle: true,
			},
			favicon: "/favicon.ico",
			// A light system gets the favicon drawn for light backgrounds.
			head: [
				{
					tag: "link",
					attrs: {
						rel: "icon",
						href: "/favicon-light.ico",
						media: "(prefers-color-scheme: light)",
					},
				},
			],
			social: [
				{
					icon: "github",
					label: "GitHub",
					href: "https://github.com/neblens/kourou",
				},
			],
			customCss: [
				"@fontsource-variable/manrope",
				"@fontsource-variable/inter",
				"@fontsource-variable/jetbrains-mono",
				"./src/styles/theme.css",
			],
			routeMiddleware: "./src/routeData.ts",
			sidebar: [
				{
					label: "Use",
					items: [
						"use/overview",
						"use/quickstart",
						{
							label: "Concepts",
							items: [{ autogenerate: { directory: "use/concepts" } }],
						},
						{
							label: "Guides",
							items: [{ autogenerate: { directory: "use/guides" } }],
						},
						{
							label: "Reference",
							items: [
								"use/reference/api-conventions",
								"use/reference/client-conventions",
								...apiGroups.map(([label, directory]) => ({
									label: `API: ${label}`,
									collapsed: true,
									items: [
										{
											autogenerate: {
												directory: `use/reference/api/${directory}`,
											},
										},
									],
								})),
							],
						},
					],
				},
				{
					label: "Operate",
					items: [
						"operate/overview",
						"operate/install-kouadm",
						"operate/quickstart",
						...operateGuideGroups.map(([label, directory, subgroups]) => ({
							label,
							items: subgroups
								? subgroups.map(([subLabel, sub]) => ({
										label: subLabel,
										items: [
											{
												autogenerate: {
													directory: `operate/guides/${directory}/${sub}`,
												},
											},
										],
									}))
								: [
										{
											autogenerate: {
												directory: `operate/guides/${directory}`,
											},
										},
									],
						})),
						{
							label: "Security",
							items: [{ autogenerate: { directory: "operate/security" } }],
						},
						{
							label: "Client reference",
							items: [
								"operate/reference/client/set-up-a-client",
								"operate/reference/client/conventions",
								...clientGroups.map(([label, directory]) => ({
									label,
									collapsed: true,
									items: [
										{
											autogenerate: {
												directory: `operate/reference/client/${directory}`,
											},
										},
									],
								})),
							],
						},
					],
				},
			],
			expressiveCode: {
				themes: ["starlight-dark"],
				// 7:1 on the theme's own background keeps every token above 4.5:1 on the lighter navy 900 code blocks of the dark theme.
				minSyntaxHighlightingColorContrast: 7,
				styleOverrides: {
					codeBackground: "var(--kourou-code-bg)",
					borderRadius: "16px",
					frames: { terminalBackground: "var(--kourou-code-bg)" },
				},
			},
			components: {
				Footer: "./src/components/Footer.astro",
				Head: "./src/components/Head.astro",
				SocialIcons: "./src/components/SocialIcons.astro",
			},
		}),
	],
});
