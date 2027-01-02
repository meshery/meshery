---
title: Create Models
description: A comprehensive guide on creating models in Meshery, covering both CLI and UI methods.
aliases: 
- /guides/configuration-management/generating-models
categories: [configuration]
---

Meshery offers two primary ways to bring models into your system: **Create** and **[Import]({{< ref "guides/configuration-management/importing-models/index.md" >}})**.

- **Import** is ideal when you already have a model definition file (e.g., JSON, CSV) and simply want to bring it into Meshery.
- **Create** is the recommended approach if you are starting fresh. A wizard in Meshery UI walks you through building a model step by step.

This page walks you through the **Create** workflow, which gives you full control over naming, styling, and categorizing your model while sourcing its CRDs from GitHub or ArtifactHub.

> Tip: If you don’t have any files yet, start with **Create**. You can always [export]({{< ref "guides/configuration-management/exporting-models/index.md" >}}) or re-import your model later.

{{< tabs id="creating-models-tabs" >}}
Meshery UI | fa fa-desktop

<p>The URL Create feature allows you to create models in Meshery by providing URLs to source repositories or package registries. Here's how to use it:</p>

<h4>Step 1: Open the Model Generation Interface</h4>
<p>Open the Registry: click your avatar in the top right and choose <strong>Registry</strong>, or go to <strong>Settings</strong> &gt; <strong>Registry</strong>. On the <strong>Models</strong> tab, click <strong>Create Model</strong>. To try it without installing Meshery, use the <a href="https://playground.meshery.io/settings?settingsCategory=Registry&tab=Models">Registry in the Meshery Playground</a>.</p>

<a href="./images/create-ui-where.gif">
    <img src="./images/create-ui-where.gif" alt="registry generate model" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 2: Set Up Your Model Name</h4>
<p>Enter the following names for your model:</p>
<ul>
  <li><strong>Model Name:</strong> This is the unique, system identifier. Use lowercase letters and hyphens only (no spaces). <br>Example: <code>cert-manager</code></li>
  <li><strong>Model Display Name:</strong> This is the friendly name displayed in the UI. It can include spaces and uppercase letters. <br>Example: <code>Cert Manager</code></li>
</ul>

<a href="./images/create-ui-name.png">
    <img src="./images/create-ui-name.png" alt="registry generate model name" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 3: Set Model Categorization</h4>
<p>Select the appropriate <strong>Category</strong> and <strong>Subcategory</strong> from the dropdowns. If your model doesn't match any available category, choose Uncategorized to ensure it can be easily located later.</p>

<a href="./images/create-ui-category.png">
    <img src="./images/create-ui-category.png" alt="registry generate model categorization" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 4: Configure Model Styling</h4>
<p>Customize your model's appearance:</p>
<ul>
  <li><strong>Logos:</strong> Upload separate images for dark and light themes.</li>
  <li><strong>Colors:</strong> Define the primary and secondary colors for your model's visual elements.</li>
  <li><strong>Icon Shape:</strong> Choose a shape for the model’s icon as displayed in the UI.</li>
</ul>
<p>Note: If you don't provide custom styling, Meshery's default values will be used.</p>

<a href="./images/create-ui-styling.png">
    <img src="./images/create-ui-styling.png" alt="registry generate model styling" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 5: Provide the Source Location</h4>
<p>Specify the source for your model by entering one of the following URL types:</p>
<ul>
  <li>
    <strong>GitHub Repository:</strong><br>
    Enter a URL using the following format:  
    <code>git://github.com/[organization]/[repository]/[branch]/path/to/crds</code><br>
    Example:  
    <code>git://github.com/cert-manager/cert-manager/master/deploy/crds</code>
  </li>
  <li>
    <strong>ArtifactHub Package:</strong><br>
    Enter a search URL or a package page URL, in one of these formats:
    <code>https://artifacthub.io/packages/search?ts_query_web=[model-name]</code><br>
    <code>https://artifacthub.io/packages/[kind]/[repository]/[package]</code><br>
    Example:
    <code>https://artifacthub.io/packages/search?ts_query_web=cert-manager</code><br>
    For either format, Meshery searches Artifact Hub for the <strong>Model Name</strong> you entered earlier and uses the best-ranked result. The URL does not select a specific package or version.
  </li>
</ul>
<p>The wizard checks the URL against the source you select, and checks it again if you switch sources. <strong>Next</strong> stays disabled until the URL matches that source's format.</p>
<p>Meshery Server accepts <code>http://</code> and <code>https://</code> source URLs, plus <code>git://</code> URLs on <code>github.com</code> only. It rejects URLs that name <code>localhost</code>, a cloud metadata host, or a private or otherwise reserved IP address. It also rejects a model name that contains <code>/</code> or <code>\</code>, or that begins or ends with a space.</p>

{{% alert color="light" title="Need a Source URL?" %}}
Check the<code>sourceURL</code>column in the <a href='https://docs.google.com/spreadsheets/d/1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw' target='_blank' rel='noopener'>Meshery Integration Sheet</a> and try one of the listed sources.
{{% /alert %}}

<a href="./images/create-ui-source.png">
    <img src="./images/create-ui-source.png" alt="registry generate model source selection" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 6: Additional Settings</h4>
<ul>
<li><strong>Visual Annotation Only:</strong> Mark this option if your model is intended solely for visual diagramming rather than infrastructure management. Leave it off for models you will deploy. Clicking Generate registers the model immediately; the wizard has no separate Immediate Registration toggle.</li>
</ul>

<a href="./images/create-ui-details.png">
    <img src="./images/create-ui-details.png" alt="registry generate model additional settings" style="width: 50%; max-width: 400px;">
  </a>

{{% alert color="light" title="Visual Annotation Models" %}}
When a model is marked for visual annotation only, it means the model will be used purely for visualization and diagramming purposes within Meshery's interface, rather than for actual infrastructure management.
{{% /alert %}}

<h4>Step 7: Finalize and Create Your Model</h4>
<p>Review your model details. If everything looks good, click "Generate" to create your model.</p>
<p>Meshery will process the provided source URL, extract the necessary information, and create the model based on the specified details.</p>
<p>If you want to make any changes before generation, you can go back to the previous steps using the navigation buttons and edit the details as needed.</p>

<a href="./images/create-ui-finalize.png">
    <img src="./images/create-ui-finalize.png" alt="registry generate model generate" style="width: 50%; max-width: 400px;">
  </a>

<h4>Step 8: Check Model Generation Status</h4>
<p>Once the model is successfully generated, a confirmation message will appear. You'll be able to view the model along with its components and relationships directly in the Registry page.</p>
<p>If any issues occur, Meshery will display an error message detailing what went wrong so you can correct it and try again.</p>
<p>A notification will also appear in the <a href="{{< ref "guides/infrastructure-management/notification-management/index.md" >}}">Notification Center</a> to confirm whether the operation succeeded or failed, providing additional context if needed.</p>

{{% alert color="warning" title="Note on Deletion" %}}
You cannot delete a generated model from Meshery UI. To stop using it, mark it as ignored. To delete it, pass the exact model name to <code>mesheryctl model delete &lt;model-name&gt;</code>.
{{% /alert %}}

<!-- tab -->
mesheryctl | fa fa-terminal

<h3>Prerequisites:</h3>
<ul>
  <li>Fork the <a href="https://github.com/meshery/meshery" target="_blank" rel="noopener">meshery/meshery repository.</a></li>
  <li>Install the Meshery CLI by following the <a href="{{< ref "installation/_index.md" >}}" target="_blank" rel="noopener">installation instructions.</a></li>
</ul>

{{% alert color="info" title="Generating Models does not require Meshery Server" %}}
Meshery Server is not required to generate models. The Meshery CLI can be used to generate models. Model and Component generation logic is MeshKit. `mesheryctl` and Meshery Server both utilize MeshKit's libraries for ongoing programmatic generation of models and components.
{{% /alert %}}

<br />

{{< tabs id="mesheryctl-tabs" level="2" >}}
<!-- tab -->
Using Scaffold (model init) | fa fa-folder-tree

<p>The scaffold workflow is the most direct way to hand-author a model - especially an <strong>annotation-only</strong> model (a curated set of icons used purely for visual diagramming). Unlike the CSV and Spreadsheet workflows, it does not require forking <code>meshery/meshery</code> or a Google Spreadsheet credential; it produces model files locally, packages them as an OCI image, and registers them into a running Meshery Server.</p>

<h4>1. Scaffold the model</h4>
<p>Generate the folder structure with <code>mesheryctl model init</code>:</p>
<code>mesheryctl model init digitalocean-icons --version v0.1.0</code>
<p>This creates:</p>
<code>
digitalocean-icons/
<br />└── v0.1.0/
<br />&nbsp;&nbsp;&nbsp;&nbsp;├── model.json          # model definition (name, displayName and version are pre-filled from the argument and --version; releases without meshery/meshery#23362: see the warning below)
<br />&nbsp;&nbsp;&nbsp;&nbsp;├── components/
<br />&nbsp;&nbsp;&nbsp;&nbsp;│&nbsp;&nbsp;&nbsp;└── component.json  # sample component, already referencing this model (releases without meshery/meshery#23362: see the warning below); add one JSON file per component
<br />&nbsp;&nbsp;&nbsp;&nbsp;├── relationships/
<br />&nbsp;&nbsp;&nbsp;&nbsp;│&nbsp;&nbsp;&nbsp;└── relationship.json  # sample relationship (see the warning below)
<br />&nbsp;&nbsp;&nbsp;&nbsp;├── connections/
<br />&nbsp;&nbsp;&nbsp;&nbsp;└── credentials/
</code>

<h4>2. Edit <code>model.json</code></h4>
<p>Open <code>digitalocean-icons/v0.1.0/model.json</code> and set the model's identity and appearance:</p>
<ul>
  <li><code>category.name</code> and <code>subCategory</code> - e.g. <code>Platform</code> / <code>Cloud Provider</code>.</li>
  <li><code>registrant.kind</code> - e.g. <code>meshery</code>.</li>
  <li><code>description</code> - a short summary of what the model provides.</li>
  <li><code>metadata.svgColor</code> and <code>metadata.svgWhite</code> - the model's display icon, as a JSON-escaped SVG string. The SVG's attribute quotes make raw markup invalid JSON, so generate the value with <a href="https://jqlang.org/download/" target="_blank" rel="noopener">jq</a> (install it first; macOS 15 and later include it): <code>sed 's/&lt;?xml[^&gt;]*?&gt;//' icon.svg | jq -Rs .</code>, which drops any <code>&lt;?xml ...?&gt;</code> header and escapes quotes and newlines, and paste the whole output, including its surrounding quotes.</li>
  <li><code>metadata.isAnnotation</code> - set to <code>true</code> for an annotation-only (visual diagramming) model.</li>
</ul>

<h4>3. Add one component per capability</h4>
<p><code>model init</code> drops a single sample component under <code>components/</code>. Add one JSON file per component (delete the sample if unused). For each component set:</p>
<ul>
  <li><code>displayName</code> - the human-readable name shown in the UI (e.g. <code>DO Logo Icon Blue</code>).</li>
  <li><code>component.kind</code> - the unique identifier for the component (e.g. <code>do-logo-icon-blue</code>).</li>
  <li><code>styles.svgColor</code> and <code>styles.svgWhite</code> - the component's SVG, JSON-escaped the same way.</li>
  <li><code>metadata.isAnnotation</code> - <code>true</code> for annotation components.</li>
</ul>

{{% alert color="warning" title="Scaffold fixes required until the fixes below reach your release" %}}
A scaffold from a mesheryctl and Meshery Server release that predates the fixes linked below does not import as generated. This is true of v1.0.76 and v1.0.77. Before building, fix these:
<ul>
  <li><strong>Version and model name.</strong> <code>model.json</code> is written with version <code>v0.0.1</code> whatever you pass to <code>--version</code>, so set <code>version</code> and <code>model.version</code> yourself. The nested <code>model.name</code> in the sample component and relationship is <code>untitled-model</code>; set it to your model name. Fixed in <a href="https://github.com/meshery/meshery/pull/23362">meshery/meshery#23362</a>; drop this step once you run a <code>mesheryctl</code> release that includes it.</li>
  <li><strong>Component schemaVersion.</strong> Meshery Server rejects the scaffolded <code>components.meshery.io/v1beta3</code> component at import with "No valid component or relationship found in the Model provided". Set each component's <code>schemaVersion</code> to <code>components.meshery.io/v1beta1</code> (or <code>v1beta2</code>), and leave the model's at <code>models.meshery.io/v1beta2</code>. Fixed in <a href="https://github.com/meshery/meshkit/pull/1165">meshery/meshkit#1165</a>; drop this step once your Meshery Server includes a MeshKit release with it.</li>
  <li><strong>Sample relationship.</strong> The scaffolded <code>relationships.meshery.io/v1beta3</code> relationship is also rejected, and the import reports "encountered error for 1 entity (1 relationship)". Delete <code>relationships/relationship.json</code>, or replace it with a <code>v1beta2</code> or <code>v1alpha3</code> relationship. Tracked in <a href="https://github.com/meshery/meshkit/issues/1164">meshery/meshkit#1164</a>.</li>
</ul>
{{% /alert %}}

<h4>4. Package the model as an OCI image</h4>
<code>mesheryctl model build digitalocean-icons/v0.1.0</code>
<p>This writes an OCI artifact named <code>&lt;model&gt;-&lt;version&gt;.tar</code> (e.g. <code>digitalocean-icons-v0.1.0.tar</code>) to your current directory.</p>

<h4>5. Register the model into a Meshery Server</h4>
<p>Import the packaged artifact (or the model directory) into your connected Meshery Server. This step requires a running server and an authenticated <code>mesheryctl</code> context (see <a href="{{< ref "reference/mesheryctl/system/login.md" >}}"><code>mesheryctl system login</code></a>):</p>
<code>mesheryctl model import -f digitalocean-icons-v0.1.0.tar</code>
<p>Verify the result:</p>
<code>mesheryctl model view digitalocean-icons</code>
<p>See <a href="{{< ref "guides/configuration-management/importing-models/index.md" >}}">Importing Models</a> for the full set of import sources and <a href="{{< ref "guides/configuration-management/push-pull-model-image.md" >}}">Push or Pull a Model Image</a> for packaging details.</p>

<!-- tab -->
Using CSV | fa fa-list

<h4>1. Understanding the Template Directory</h4>
<p>Inside your forked Meshery repository, you'll find the <code>template-csvs</code> directory containing three essential CSV files:</p>
<code>
    mesheryctl/templates/template-csvs/
    <br />
    ├── Models.csv       # Define model metadata and core properties
    <br />
    ├── Components.csv   # Specify individual components and their characteristics
    <br />
    └── Relationships.csv # Define how components interact and connect
    <br />
</code>

<h4>2. Customizing Your Model</h4>
<p>Creating your model involves modifying these CSV files to match your specific requirements. When making changes, you have two valuable references at your disposal: the existing entries in the CSV files serve as practical examples, while the <a href="https://docs.google.com/spreadsheets/d/1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw">integration spreadsheet</a> provides comprehensive documentation of all possible fields and their purposes.</p>

<h4>3. Generating Your Model</h4>
<p>Before generating from local CSVs, give every relationship row a nonempty <code>filename</code> in <code>Relationships.csv</code>. Use a distinct <code>.json</code> filename for each relationship.</p>
<p>Once you've customized your CSV files, you can generate your model using a single command. Ensure you're in the root directory of your forked Meshery repository, as this maintains the correct file path relationships:</p>
<code>mesheryctl registry generate --directory mesheryctl/templates/template-csvs --model "YOUR_MODEL_NAME"</code>
<p>The <code>--directory</code> flag takes the path to the folder that contains <code>Models.csv</code> and <code>Components.csv</code> (<code>Relationships.csv</code> is optional). This path is CSV-driven and does <strong>not</strong> require a Google Spreadsheet credential.</p>

<h4>4. Locating Generated Files</h4>
<p>After successful generation, <code>mesheryctl</code> writes your model's files to the repository's <code>models/</code> directory, or to the directory you pass with <code>-o</code>. With the default output, find them at <code>meshery/models/[YOUR_MODEL_NAME]/</code>. Take time to review these generated files to ensure they accurately reflect your intended model structure.</p>

<h4>5. Troubleshooting</h4>
<p>If <code>mesheryctl registry generate --directory</code> fails while reading the directory, check the CSV files before changing the model definition.</p>
<ul>
  <li><strong>Missing model or component CSV:</strong> Point <code>--directory</code> at the folder containing both files. The generator skips subdirectories and files without a lowercase <code>.csv</code> extension. It identifies each file by its contents, so renaming a file alone may not help. Check for <code>modelDisplayName</code> in the models file and <code>component</code> in the components file within the first two CSV records of each.</li>
  <li><strong>Error reading the second row:</strong> Check for empty or header-only exports. Check every CSV file in the directory, including unrelated exports. The default discovery path reads the first two records of each lowercase <code>.csv</code> file. <code>--skip-relationships</code> can help narrow the problem, but a successful run with that flag does not prove the relationships file caused the error.</li>
  <li><strong>Zero models generated:</strong> The command can exit successfully without generating a model. If you passed <code>--model</code>, check that its value exactly matches the <code>model</code> column in <code>Models.csv</code>, including case. The summary counts models for which new components were written, so a count of zero can also mean that a run found no new components, including when the model’s output files already exist. Check the summary and the log directory (by default, <code>~/.meshery/logs/registry/</code>).</li>
</ul>

<!-- tab -->
Using Integration Spreadsheet | fa fa-table

<h3>Setting Up Your Environment</h3>
<p>Before you begin working with the Integration Spreadsheet, you'll need to complete several important setup steps:</p>

<h4>1. Prepare a Spreadsheet</h4>
<p>Make your own copy of the <a href="https://docs.google.com/spreadsheets/d/1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" target="_blank" rel="noopener">Meshery Integration Sheet</a> using <strong>File &gt; Make a copy</strong>. Keep the Models, Components, and Relationships tabs in your copy. The generator writes updates back to this copy. Note the spreadsheet ID between <code>/d/</code> and <code>/edit</code> in its URL. If you cannot copy the sheet, start from the templates in the <strong>Using CSV</strong> workflow.</p>

<h4>2. Create a Google Service Account</h4>
<ol>
  <li>Select a Google Cloud project and <a href="https://console.cloud.google.com/apis/library/sheets.googleapis.com" target="_blank" rel="noopener">enable the Google Sheets API</a>.</li>
  <li><a href="https://docs.cloud.google.com/iam/docs/service-accounts-create" target="_blank" rel="noopener">Create a service account</a> in that project and <a href="https://docs.cloud.google.com/iam/docs/keys-create-delete#creating" target="_blank" rel="noopener">download a JSON key</a>. Store the key outside your repository.</li>
  <li>Open the spreadsheet's <strong>Share</strong> dialog. Add the service account email from the JSON key's <code>client_email</code> field and grant it <strong>Editor</strong> access. The generator uses this account to read the spreadsheet's metadata and write updates to the sheet.</li>
</ol>

<h4>3. Load the Credential for mesheryctl</h4>
<p>The <code>--spreadsheet-cred</code> flag expects the base64-encoded contents of the JSON key. In the shell where you will run <code>mesheryctl</code>, load the key into a variable:</p>

<pre><code>SHEET_KEY_FILE="/path/to/service-account-key.json"
SHEET_CRED="$(base64 &lt; "$SHEET_KEY_FILE" | tr -d '\n')"</code></pre>

<p>Treat both the JSON key and its base64 encoding as secrets. Keep them out of shell startup files and version control.</p>

{{% alert color="warning" title="Invalid Google Sheets credential" %}}
A malformed <code>SHEET_CRED</code> causes an <code>Invalid Google Sheets credential</code> error, which includes the reason the credential was rejected. An empty one causes a <code>Spreadsheet Credentials is required</code> error. In the same shell where you will run <code>mesheryctl</code>, check the variable with <code>test -n "${SHEET_CRED:-}"</code>. The check succeeds when the variable is nonempty and prints nothing. If the check fails or the error persists, verify the JSON key path and load the credential again.
{{% /alert %}}

<h4>4. Make the CSV Tabs Available to mesheryctl</h4>
<p>After reading the spreadsheet metadata, the generator downloads the tab data as CSV without the service account credential. Use only a copy containing data you can share publicly. In that copy, select <strong>File &gt; Share &gt; Publish to web</strong> and publish the Models, Components, and Relationships tabs as CSV. For private data, export the three tabs as <code>Models.csv</code>, <code>Components.csv</code>, and <code>Relationships.csv</code> into one folder, keeping their column headers. Follow <strong>Using CSV</strong> and pass the folder containing your exports to <code>--directory</code>.</p>

<h3>Working with the Integration Spreadsheet</h3>
<p>Once your environment is set up, you can begin working with the spreadsheet:</p>

<h4>1. Adding Your Model</h4>
<p>The integration spreadsheet contains existing model definitions that serve as practical examples. You can either create a new entry following the patterns in existing rows, or practice by generating an existing model first to understand the process. Each row represents a complete model definition, use them as reference for creating a new row.</p>

<h4>2. Generating the Model</h4>
<p>Use mesheryctl to generate your models. Make sure to run the command inside your forked <code>meshery/meshery</code> repo</p>
<code>mesheryctl registry generate --spreadsheet-id "YOUR_SPREADSHEET_ID" --spreadsheet-cred "$SHEET_CRED" --model "YOUR_MODEL_NAME"</code>

<p>The command will:</p>
<ul>
  <li>Read your spreadsheet data</li>
  <li>Validate the model definition</li>
  <li>Generate the model files</li>
  <li>For error logs, check <code>~/.meshery/logs/registry/</code></li>
</ul>

<h4>3. Verification</h4>
<p>The model will be generated in <code>meshery/models/[YOUR_MODEL_NAME]</code></p>

{{% alert color="info" title="Using Meshery CLI with the Meshery Registry and Meshery Models" %}}
Meshery CLI has a set of commands that pertain to the lifecycle management of models:

- `mesheryctl registry` generates models from CSV files or the integration spreadsheet.
- `mesheryctl model` lists, views, imports, exports, and deletes models in Meshery Server. `mesheryctl model build` packages a model into an OCI image locally, without Meshery Server.
- `mesheryctl component` lists, searches, and views components in Meshery Server.
- `mesheryctl relationship` manages relationships in Meshery Server.
{{% /alert %}}

{{< /tabs >}}

{{< /tabs >}}
