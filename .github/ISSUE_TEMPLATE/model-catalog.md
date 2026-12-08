---
name: 🖥 💡 Model Catalog
about: Create, export, and publish models in the Meshery Catalog
title: '[Model catalog]'
labels: 
- area/models
- hacktoberfest
- help wanted
assignees: ''
---
### Design description
<!-- A brief description of the design -->

### Pre-requisites
<!-- Add Pre-requisites -->
- 🛠️[Mesheryctl installation](https://docs.meshery.io/installation/mesheryctl)
- 📚[Publishing models](https://meshery.io/catalog/models#:~:text=%C3%97-,Publish%20Your%20Own%20Model,-Using%20Meshery%27s%20Registry)

### Implementation
<!-- Add your model publishing instructions -->
- Fork the meshery/meshery repository.
- Run `mesheryctl system start`
- Head to [models](https://github.com/meshery/meshery/tree/master/models) in your local meshery repository
- Inside the `models` directory, scaffold your model with `mesheryctl model init <name>`
- Edit the generated component and relationship definitions before importing. The scaffold uses `v1beta3` component and relationship schemas, which the Meshery Server import path with MeshKit v1.0.29 does not accept as-is. Use `components.meshery.io/v1beta1` or `components.meshery.io/v1beta2` for components, and `relationships.meshery.io/v1beta2` or `relationships.meshery.io/v1alpha3` for relationships. See the [Creating models guide](https://docs.meshery.io/guides/configuration-management/creating-models) for details.
- Keep at least one valid component or relationship definition before importing. Do not remove both sample definitions and import only `model.json`; a model without a valid component or relationship cannot be imported.
- Edit the model definition, then from the repository root import it with `mesheryctl model import --file models/<name>/<version>`
- From the repository root, build the model OCI image with `mesheryctl model build <name>/<version> -p models`

Now to publish your model to catalog:
- Fork the meshery/meshery.io repository.
- Create a new branch in your fork of the meshery/meshery.io repository.
- Add your model definition (see [template](https://github.com/meshery/meshery.io/blob/master/collections/_custom-models/_custom-model-definition-template.md) for reference) to the collections/_custom-models directory.
- Add your model oci artifact file to the assets/modelsFiles directory.
- Create a pull request to the meshery/meshery.io repository.
- Once your pull request is merged, your model will be available in the next Meshery release.

---
- 🙋🏾🙋🏼 Questions: [Discussion Forum](https://discuss.meshery.io) and [Community Slack](https://slack.meshery.io)

### Additional resources

- 📚 [Models](https://docs.meshery.io/concepts/logical/models)
- 📚 [Creating models](https://docs.meshery.io/guides/configuration-management/creating-models#create-models)
- 📚 [Components](https://docs.meshery.io/concepts/logical/components)
- 📚 [Connections](https://docs.meshery.io/concepts/logical/connections)
- 📚 [Credentials](https://docs.meshery.io/concepts/logical/credentials)
- 📚 [Relationships](https://docs.meshery.io/concepts/logical/relationships)
- 👨‍💻 [Models Repository](https://github.com/meshery/meshery/tree/master/models)
- 📺 [Self-paced Contributor Trainings](https://meshery.io/talks-and-trainings#trainings)