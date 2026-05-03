from setuptools import setup, find_packages

setup(name='skygrep',
      version='0.71',
      description='Grep skytap logs',
      author='Skytap',
      packages=find_packages(exclude="tests"),
      install_requires=['elasticsearch==7.10.1',
          'dateparser==1.1.1',
          'urllib3==1.23',
          'chardet<3.0.3'],
      scripts=['skygrep'],
      zip_safe=False,
      classifiers=[
          'Programming Language :: Python :: 3',
          'License :: Other/Proprietary',
          'Operating System :: OS Independent',
      ],
      python_requires='>=3.5',
)
