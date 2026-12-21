# Gno.land

Welcome to the official documentation of Gno.land.

Gno.land is a smart contract platform built on a novel interpretation of Go
(Golang) for blockchain, created to enable powerful, modular, and secure
decentralized applications with a minimalist approach and excellent developer
experience.

## Use Gno.land

Start exploring and using Gno.land. Setup essential tools, interact with the
chain and its dApps.

- [Discover Gno.land](users/discover-gnoland.md) - Discover the Gno.land ecosystem and explore available tools for interacting with the blockchain.
- [Using the `gnoweb` interface](users/explore-with-gnoweb.md) - Learn how to use `gnoweb` to browse realm code, view rendered content, and explore the Gno.land ecosystem.
- [Installing and using the `gnokey` wallet](users/using-gnokey.md) - Learn how to manage keys and interact with Gno.land networks using the `gnokey` command-line tool.
- [Example `boards`](users/example-boards.md) - Follow a complete workflow for using and interacting with community board realms.
- [Third-party wallets](users/third-party-wallets.md) - Discover compatible third-party wallets and how to use them with Gno.land networks.
- [Become a power user](users/power-users.md) - Take your Gno.land journey further with social networks, community resources, and development tools.

## Build on Gno.land

Get started with Gno development. Learn how to work with Gno tools, use
Gno-specific features, connect to Gno apps with clients, and more.

- [What is Gno](builders/what-is-gno.md) - An introduction to Gno, a blockchain implementation of Go created by Cosmos co-founder Jae Kwon, highlighting its similarities to Go, security features, and advantages over other smart contract languages.
- [Installation](builders/install.md) - Install the Gno toolchain (gnokey, gno, gnodev, gnobro, gnoweb) using the one-line installer, from source, or via Docker.
- [Getting started](builders/getting-started.md) - Shortest path from zero to a working local chain and your first on-chain transaction. Install included.
- [Quick Start](builders/quickstart.md) - Commands-only path for readers who already know Go and want to skip the narrative.
- [Editor Setup](builders/editor-setup.md) - Configure your editor with LSP support, autocompletion, and formatting for `.gno` files.
- [Tutorial: `minisocial` dApp](builders/tutorial-minisocial.md) - Build a complete social media application while learning the full local development workflow for Gno packages.
- [RPC clients](builders/rpc-clients.md) - Discover how to connect external applications to Gno.land networks using both Go and JavaScript clients.
- [Querying on-chain state](builders/query-state-api.md) - The ABCI query endpoints that return structured JSON, for frontends, explorers and developer tools.
- [Contributor guide](builders/contributor-guide.md) - Learn what makes a great Gno.land contributor and how to showcase your work in the ecosystem.
- [Running a node](builders/running-a-node.md) - Start here if you were about to run a node: most use cases don't need one. Routes you to `gnodev`, public RPC, a full node, a validator, or a local chain.

## References

Learn about core concepts found in Gno.land & Gno.

- [Effective Gno](resources/effective-gno.md) - Learn how to write Gno following best practices, including counter-intuitive good practices specific to blockchain
- [Packages](resources/gno-packages.md) - Learn about realms, pure packages, smart contracts, dApps and how they're organized in the Gno.land ecosystem.
- [Community Packages](resources/community-packages.md) - How to treat the community-maintained packages under `examples/gno.land/p/...` as dependencies rather than official APIs.
- [Data Structures](resources/gno-data-structures.md) - Learn about arrays, slices, maps, structs, pointers, and when to use AVL trees for efficient storage.
- [Networks](resources/gnoland-networks.md) - Mainnet, the current testnet, staging and devnets — their purposes, chain ids, RPC endpoints and deployment files.
- [JSON-RPC endpoints](resources/rpc-endpoints.md) - Transport-level reference for the node RPC interface: the available methods, Amino JSON encoding, and what the interface does not provide.
- [Users and Teams](resources/users-and-teams.md) - Understand user registration, namespace ownership, and team collaboration in the Gno.land ecosystem.
- [Gas Fees](resources/gas-fees.md) - Learn about gas pricing, estimation, and optimization strategies in Gno.land.
- [Storage Deposit](resources/storage-deposit.md) - Learn how storage deposits work, including costs, refunds, and cleanup incentives in Gno.land.
- [Standard libraries](resources/gno-stdlibs.md) - An overview of the standard libraries found in the Gno language and how they enhance blockchain functionality.
- [Configuring Gno Projects](resources/configuring-gno-projects.md) - Using gnomod.toml & gnowork.toml to configure your Gno packages.
- [`gnokey` command reference](resources/gnokey.md) - The `gnokey` command list, how to send transactions, and the queries for accounts, balances and packages, with flags and examples.
- [Local development with `gnodev`](resources/gnodev.md) - Reference for the local node, its features and flags, and the hot-reload development loop.
- [Testing Gno](resources/gno-testing.md) - Learn how to run and test Gno code locally using the built-in testing framework.
- [Working with Realms](resources/realms.md) - Working with realms and environment variables.
- [Interrealm Specification](resources/gno-interrealm.md) - How inter-realm communication works, and how the design got here.
- [Diagnostics: codes and `gno explain`](resources/gno-diagnostics.md) - Stable error codes, `gno lint -format=human|json`, and how to add a code.
- [Interrealm Specification v2](resources/gno-interrealm-v2.md) - The standalone specification as implemented at current HEAD. Supersedes the above where they disagree.
- [Security: threat-class taxonomy](resources/gno-security.md) - The numbered threat classes referenced from `// SECURITY (Class-N …)` comments across the codebase.
- [Security guide for realm authors](resources/gno-security-guide.md) - Long-form companion to the taxonomy: cross-realm attack vectors and the defensive patterns for each.
- [Contract review guide for AI agents](resources/gno-ai-contract-review.md) - Condensed reference for agents performing security review of `.gno` code.
- [Gno Memory Model](resources/gno-memory-model.md) - A peek under the hood of the Gno Virtual Machine.
- [Comparison of ways to communicate with Gno.land](resources/comparison-of-ways-to-interact-with-gnoland.md) - An overview of the various methods to interact with Gno.land, mainly for developers writing applications.
- [Glossary of Gno terms](resources/glossary.md) - List of common terms found in the Gno.land ecosystem, from technical concepts to tools and components.
- [Go - Gno compatibility](resources/go-gno-compatibility.md) - A detailed compatibility list between Go and Gno features, including supported keywords, types, and standard libraries.
- [GnoConnect Specification](resources/gnoconnect.md) - Standard for connecting wallets, clients, and SDKs to Gno blockchains.
- [Sign-data](resources/sign-data.md) - The off-chain proof that an address is yours: its document, and what wallets and services check.
- [Gno Examples](https://github.com/gnolang/gno/tree/master/examples) - A large library of existing pure packages and realms to use and learn from.
- [Gno Workshops](https://github.com/gnolang/workshops) - Previous workshops and presentations by the Gno.land team and the community.
- [Awesome Gno](https://github.com/gnoverse/awesome-gno) - Curated, ever-growing collection of the best Gno tools, libraries, projects, and resources from the community.
