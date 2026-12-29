# Sources and notices

## Azure LLM inference trace 2023

[Microsoft Azure Public Dataset](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/AzureLLMInferenceDataset2023.md) provides the source data under [Creative Commons Attribution 4.0 International](https://creativecommons.org/licenses/by/4.0/). See the [upstream license](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/LICENSE).

Please retain the following citation with the excerpts and derived material.

Pratyush Patel, Esha Choukse, Chaojie Zhang, Aashaka Shah, Íñigo Goiri, Saeed Maleki and Ricardo Bianchini. [Splitwise: Efficient generative LLM inference using phase splitting](https://www.microsoft.com/en-us/research/publication/splitwise-efficient-generative-llm-inference-using-phase-splitting/). ISCA 2024.

QueueWeave excerpts and splits two CSV files from this dataset. The files keep 18 minutes of timestamps and token counts. The software combines service classes as logical tenants, constructs IDs and relative arrivals, and assigns simulated service times and scheduling costs. The [methodology](https://github.com/zfen0061-lang/queueweave-llm/blob/main/docs/azure.md) identifies the source files, row ranges, units and transformations. Azure did not supply the simulated performance results. No endorsement is implied.

## Go distribution

The compiled Windows programs and the WebAssembly bundle contain Go runtime and standard library code. The offline HTML also includes the matching Go WebAssembly JavaScript runtime. The [Go license](https://github.com/zfen0061-lang/queueweave-llm/blob/main/third_party/GO-LICENSE.txt) accompanies the binaries and is embedded in the HTML.

## Algorithms

The scheduler adapts the deficit round-robin principle for non-preemptive requests. See M. Shreedhar and George Varghese, [Efficient Fair Queuing Using Deficit Round-Robin](https://web.stanford.edu/class/ee384x/EE384X/papers/DRR.pdf). The Go implementation and experiments here are specific to this project.
